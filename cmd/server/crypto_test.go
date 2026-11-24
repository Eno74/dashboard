package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"dashboard/internal/testutil"
)

func TestCryptoTickers(t *testing.T) {
	requests := 0
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/v1/ticker" {
			http.NotFound(w, r)
			return
		}
		if status != http.StatusOK {
			http.Error(w, "boom", status)
			return
		}
		switch r.URL.Query().Get("markets") {
		case "KRW-ETH,KRW-BTC":
			// Upbit does not promise request order.
			w.Write([]byte(`[
				{"market":"KRW-BTC","trade_price":100000000,"prev_closing_price":98000000,"signed_change_price":2000000,"signed_change_rate":0.0204,"acc_trade_price_24h":5e11,"trade_timestamp":1763510400000},
				{"market":"KRW-ETH","trade_price":4000000,"prev_closing_price":4100000,"signed_change_price":-100000,"signed_change_rate":-0.0244,"acc_trade_price_24h":2e11,"trade_timestamp":1763510401000}
			]`))
		case "KRW-BTC":
			w.Write([]byte(`[{"market":"KRW-BTC","trade_price":100000000}]`))
		default:
			http.Error(w, `{"error":{"name":"404","message":"Code not found"}}`, http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("UPBIT_BASE_URL", srv.URL)
	resetCryptoCache()
	t.Cleanup(resetCryptoCache)
	_, h := newTestServer(t, filepath.Join(t.TempDir(), "d.db"))

	rec := testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-ETH,KRW-BTC", "")
	testutil.Expect(t, rec, http.StatusOK)
	var got []CryptoTicker
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Market != "KRW-ETH" || got[1].Market != "KRW-BTC" {
		t.Fatalf("order = %+v", got)
	}
	if got[1].Price != 100000000 || got[1].ChangeRate != 2.04 || got[0].Change != -100000 ||
		got[1].At != "2025-11-19T00:00:00Z" {
		t.Errorf("ticker = %+v", got[1])
	}

	// Within the cache window the same list does not reach Upbit again.
	before := requests
	testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-ETH,KRW-BTC", ""), http.StatusOK)
	if requests != before {
		t.Errorf("cached request reached upstream")
	}

	for _, q := range []string{"", "krw-btc", "KRW-BTC,KRW-BTC", "KRW-BTC;DROP"} {
		testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets="+q, ""), http.StatusBadRequest)
	}
	testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-NOPE", ""), http.StatusNotFound)
	// A row without the required numbers is an upstream failure, not a zero price.
	testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-BTC", ""), http.StatusBadGateway)

	status = http.StatusTooManyRequests
	testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-XRP", ""), http.StatusBadGateway)
	// A 429 pauses every market list, not only the one that was throttled.
	before = requests
	testutil.Expect(t, testutil.Do(h, "GET", "/api/crypto/tickers?markets=KRW-SOL", ""), http.StatusBadGateway)
	if requests != before {
		t.Errorf("request during backoff reached upstream")
	}

	anon := httptest.NewRecorder()
	h2 := (&server{auth: testAuthConfig()}).routes()
	h2.ServeHTTP(anon, httptest.NewRequest("GET", "/api/crypto/tickers?markets=KRW-BTC", nil))
	if anon.Code != http.StatusUnauthorized {
		t.Errorf("anonymous status = %d", anon.Code)
	}
}
