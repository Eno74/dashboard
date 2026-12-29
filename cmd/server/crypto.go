package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"dashboard/internal/shared"
)

const (
	upbitDefaultBase = "https://api.upbit.com"
	// Upbit allows about 10 quotation requests per second per IP; a short cache keeps
	// several open tabs polling the same markets down to one upstream request.
	cryptoCacheTTL   = 3 * time.Second
	cryptoFailureTTL = 10 * time.Second
	cryptoMaxMarkets = 20
)

var cryptoClient = &http.Client{Timeout: 10 * time.Second}

var cryptoMarketRe = regexp.MustCompile(`^(KRW|BTC|USDT)-[A-Z0-9]{1,15}$`)

var (
	errCryptoUnknownMarket = errors.New("unknown market")
	errCryptoUpstream      = errors.New("crypto upstream failure")
	errCryptoRateLimited   = errors.New("crypto upstream rate limited")
)

// CryptoTicker is the latest Upbit trade of one market against the previous 00:00 KST close.
type CryptoTicker struct {
	Market        string  `json:"market"`
	Price         float64 `json:"price"`
	PreviousClose float64 `json:"previousClose"`
	Change        float64 `json:"change"`
	// ChangeRate is a percentage (1.25 = 1.25%).
	ChangeRate    float64 `json:"changeRate"`
	TradeValue24h float64 `json:"tradeValue24h"`
	At            string  `json:"at"`
}

type upbitTicker struct {
	Market            string   `json:"market"`
	TradePrice        *float64 `json:"trade_price"`
	PrevClosingPrice  *float64 `json:"prev_closing_price"`
	SignedChangePrice *float64 `json:"signed_change_price"`
	SignedChangeRate  *float64 `json:"signed_change_rate"`
	AccTradePrice24h  *float64 `json:"acc_trade_price_24h"`
	TradeTimestamp    *int64   `json:"trade_timestamp"`
}

type cryptoCacheEntry struct {
	fetchedAt time.Time
	tickers   []CryptoTicker
	err       error
}

// cryptoCache is keyed by base URL + market list so tests pointing at different
// servers never share entries.
var cryptoCache = struct {
	sync.Mutex
	m map[string]cryptoCacheEntry
}{m: map[string]cryptoCacheEntry{}}

// cryptoFetch lets one upstream request run at a time and guards the pacing state below.
var cryptoFetch sync.Mutex

var (
	cryptoLastUpstream time.Time
	cryptoBackoffUntil time.Time
)

// cryptoMinGap keeps upstream calls under Upbit's ~10 requests per second.
const cryptoMinGap = 120 * time.Millisecond

func (e cryptoCacheEntry) fresh(now time.Time) bool {
	ttl := cryptoCacheTTL
	if e.err != nil {
		ttl = cryptoFailureTTL
	}
	return now.Sub(e.fetchedAt) < ttl
}

func cachedCrypto(key string) (cryptoCacheEntry, bool) {
	cryptoCache.Lock()
	defer cryptoCache.Unlock()
	e, ok := cryptoCache.m[key]
	return e, ok && e.fresh(time.Now())
}

// storeCrypto also drops expired entries, so changing market lists cannot grow the map.
func storeCrypto(key string, e cryptoCacheEntry) {
	cryptoCache.Lock()
	defer cryptoCache.Unlock()
	now := time.Now()
	for k, old := range cryptoCache.m {
		if !old.fresh(now) {
			delete(cryptoCache.m, k)
		}
	}
	cryptoCache.m[key] = e
}

func resetCryptoCache() {
	cryptoCache.Lock()
	cryptoCache.m = map[string]cryptoCacheEntry{}
	cryptoCache.Unlock()
	cryptoFetch.Lock()
	cryptoLastUpstream = time.Time{}
	cryptoBackoffUntil = time.Time{}
	cryptoFetch.Unlock()
}

// parseCryptoMarkets validates the comma-separated market list, keeping request order.
func parseCryptoMarkets(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	if raw == "" || len(parts) > cryptoMaxMarkets {
		return nil, fmt.Errorf("1 to %d markets required", cryptoMaxMarkets)
	}
	seen := map[string]bool{}
	for _, m := range parts {
		if !cryptoMarketRe.MatchString(m) || seen[m] {
			return nil, errors.New("invalid market")
		}
		seen[m] = true
	}
	return parts, nil
}

func fetchUpbitTickers(r *http.Request, base string, markets []string) ([]CryptoTicker, error) {
	u := base + "/v1/ticker?markets=" + url.QueryEscape(strings.Join(markets, ","))
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := cryptoClient.Do(req)
	if err != nil {
		log.Printf("upbit ticker: request failed")
		return nil, errCryptoUpstream
	}
	defer resp.Body.Close()
	// Upbit answers 404 when any requested market does not exist.
	if resp.StatusCode == http.StatusNotFound {
		return nil, errCryptoUnknownMarket
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("upbit ticker: rate limited")
		return nil, errCryptoRateLimited
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Printf("upbit ticker: status %d", resp.StatusCode)
		return nil, errCryptoUpstream
	}
	var rows []upbitTicker
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rows); err != nil {
		log.Printf("upbit ticker: bad body")
		return nil, errCryptoUpstream
	}
	byMarket := make(map[string]upbitTicker, len(rows))
	for _, row := range rows {
		byMarket[row.Market] = row
	}
	out := make([]CryptoTicker, 0, len(markets))
	for _, m := range markets {
		row, ok := byMarket[m]
		if !ok {
			return nil, errCryptoUnknownMarket
		}
		if row.TradePrice == nil || row.PrevClosingPrice == nil || row.SignedChangePrice == nil ||
			row.SignedChangeRate == nil || row.AccTradePrice24h == nil || row.TradeTimestamp == nil {
			log.Printf("upbit ticker: missing field")
			return nil, errCryptoUpstream
		}
		out = append(out, CryptoTicker{
			Market:        m,
			Price:         *row.TradePrice,
			PreviousClose: *row.PrevClosingPrice,
			Change:        *row.SignedChangePrice,
			ChangeRate:    *row.SignedChangeRate * 100,
			TradeValue24h: *row.AccTradePrice24h,
			At:            time.UnixMilli(*row.TradeTimestamp).UTC().Format(time.RFC3339),
		})
	}
	return out, nil
}

// getCryptoTickers serves Upbit quotation tickers (read-only, public market data).
// Upstream base URL: UPBIT_BASE_URL.
func getCryptoTickers(w http.ResponseWriter, r *http.Request, _ int64) {
	markets, err := parseCryptoMarkets(r.URL.Query().Get("markets"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	base := shared.EnvOr("UPBIT_BASE_URL", upbitDefaultBase)
	key := base + "|" + strings.Join(markets, ",")

	e, fresh := cachedCrypto(key)
	if !fresh {
		cryptoFetch.Lock()
		if e, fresh = cachedCrypto(key); !fresh {
			e = fetchCryptoPaced(r, base, markets)
			// A client that gave up says nothing about the upstream.
			if r.Context().Err() == nil {
				storeCrypto(key, e)
			}
		}
		cryptoFetch.Unlock()
	}
	switch {
	case errors.Is(e.err, errCryptoUnknownMarket):
		http.Error(w, "unknown market", http.StatusNotFound)
		return
	case e.err != nil:
		http.Error(w, "crypto upstream failed", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(e.tickers)
}

// fetchCryptoPaced spaces upstream calls and, after a 429, pauses every market list,
// so changing lists cannot push the server's IP past Upbit's limit. Caller holds cryptoFetch.
func fetchCryptoPaced(r *http.Request, base string, markets []string) cryptoCacheEntry {
	now := time.Now()
	if now.Before(cryptoBackoffUntil) {
		return cryptoCacheEntry{fetchedAt: now, err: errCryptoUpstream}
	}
	if wait := cryptoMinGap - now.Sub(cryptoLastUpstream); wait > 0 {
		time.Sleep(wait)
	}
	tickers, err := fetchUpbitTickers(r, base, markets)
	cryptoLastUpstream = time.Now()
	if errors.Is(err, errCryptoRateLimited) {
		cryptoBackoffUntil = cryptoLastUpstream.Add(cryptoFailureTTL)
	}
	return cryptoCacheEntry{fetchedAt: cryptoLastUpstream, tickers: tickers, err: err}
}
