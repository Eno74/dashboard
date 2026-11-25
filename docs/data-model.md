# 데이터 모델

이슈 #1의 데이터 모델 문서다. [모듈 경계](architecture.md)와 함께 읽는다. Todo, 링크, 메모와 시간표는 계정별로 SQLite에 저장하고, 대시보드 배치는 계정별·기기별 브라우저 저장소에 둔다. 외부 응답은 아래 목표 계약과 미확인 가정을 따른다.

## 1. 현재 상태와 규칙 충돌

| 항목 | 확인한 상태 |
|---|---|
| 기존 Todo | [`todo.go`](../cmd/server/todo.go)의 `id: int64`, `title: string`, `done: bool`. SQLite에 영속 저장한다. |
| SQLite | [`schema.sql`](../internal/store/schema.sql)을 서버가 embed해 시작할 때 적용한다. 링크도 SQLite에 저장한다. |
| 웹 | `web/` 홈페이지가 브라우저 로컬 저장소를 사용한다. 학교 연동은 검증되지 않았다. |
| 범위 | Todo는 기존 API를 유지한다. Vaultwarden은 바로가기만 제공하며 비밀번호·복구키 엔티티를 만들지 않는다. CPU·GPU·메모리 사용량과 AI 사용량도 모델에 넣지 않는다. |

Google 로그인으로 계정을 구분하며, 로그인한 계정의 Google Calendar `primary`를 조회하고 일정을 추가·수정·삭제한다. 일정은 SQLite에 저장하지 않는다. OAuth 클라이언트 자격 증명과 암호화 키는 서버 환경변수로만 읽고, 계정별 refresh token은 SQLite에 암호문으로만 저장한다.

## 2. 공통 계약

- JSON 필드명은 camelCase다. 기존 Todo의 필드와 API 모양은 바꾸지 않는다.
- 서버가 발급하는 Todo·메모 ID는 SQLite `INTEGER PRIMARY KEY AUTOINCREMENT`를 사용한다. 삭제한 ID를 재사용하지 않아 다른 PC의 오래된 캐시가 새 항목을 수정하지 않게 한다.
- 링크 목록과 시간표는 묶음 교체이므로 개별 항목의 영구 공개 ID를 만들지 않는다. 위젯 인스턴스 ID는 브라우저에서 만든 UUID 문자열이다.
- API의 시각은 시간대 오프셋을 포함한 RFC 3339 문자열, SQLite의 시각은 Unix 밀리초 `INTEGER`, 캐시 시각은 `Date.now()` 밀리초다.
- 날짜는 `YYYY-MM-DD`, 요일은 ISO 번호 `1`(월)~`7`(일), 시간표 시각은 `HH:MM`이며 학교 시간대 `Asia/Seoul`로 해석한다.
- 두 PC의 동시 저장은 **서버가 마지막으로 성공시킨 저장이 이긴다**. 기기 시계로 승자를 고르거나 병합하지 않는다. 메모는 섹션별, 링크·학기 시간표·시간표 설정은 묶음별로 저장한다. 배치는 기기마다 따로라 충돌하지 않는다.
- 서버를 원본으로 하는 데이터의 브라우저 캐시는 읽기용 사본이다. 서버 저장에 실패한 입력을 저장 완료로 표시하거나 다음 접속 때 자동 전송하지 않는다.

## 3. 서버 SQLite에 둘 데이터

| 엔티티 / 테이블 | 필드와 형식 | 식별·관계·저장 규칙 |
|---|---|---|
| `Account` / `users` | `id: number`, `google_sub: string`, `email: string`, `created_at: integer` | PK `id`는 자동 증가, `google_sub`는 고유하다. API에는 `id`·`email`만 반환한다. |
| 세션 / `sessions` | `token_hash: BLOB`, `user_id: integer`, `expires_at: integer`, `created_at: integer` | PK는 쿠키 원문의 SHA-256(32바이트). `user_id`는 `users.id`를 참조하며 계정 삭제 시 함께 삭제한다. `(user_id)` 인덱스. 유효기간은 30일이며 15일 미만 남으면 갱신하되 `created_at`부터 90일을 넘기지 않는다. `created_at`은 나중에 추가한 열이며, 이전 세션은 추가된 시각을 받는다. |
| Google 토큰 / `google_tokens` | `user_id: integer`, `refresh_token: BLOB`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제한다. 토큰은 AES-256-GCM의 `nonce(12바이트) + ciphertext`로 저장하며 계정 ID를 추가 인증 데이터에 결합한다. |
| `Todo` / `todos` | `id: number`, `title: string`, `done: boolean`, 내부 `user_id: integer \| null` | PK `id`, `(user_id)` 인덱스. eclass 할 일과 별개의 수동 할 일이다. |
| `Link` / `links` | `title: string`, `url: string`, 내부 `id: integer`, `user_id: integer \| null`, `position: integer` | 내부 PK `id`는 API에 내보내지 않으며 `(user_id, position)`은 고유하다. 시작화면·대시보드는 로그인한 계정의 같은 목록을 사용한다. 해당 계정 목록 전체를 트랜잭션으로 교체한다. |
| `MemoSection` / `memo_sections` | `id: number`, `name: string`, `body: string`, `position: number`, `updatedAt: string`, 내부 `user_id: integer \| null` | PK `id`, `(user_id)` 인덱스. 섹션 하나에 이름·평문 본문 하나. 계정별 `position`은 0부터 시작하며 목록은 이 순서다. `updated_at`은 서버가 기록한다. |
| `TimetableEntry` / `timetable_entries` | `course: string`, `day: 1..7`, `start: string`, `end: string`, `room: string`, `professor: string`, `subjectCode: string`, `section: string`, 내부 `user_id: integer \| null` | 내부 PK `id`, 묶음 키 `semester: string`. `(user_id, semester)` 인덱스. 한 행은 수업 하나의 요일별 시간 구간이며 같은 수업이 여러 행일 수 있다. `subjectCode`(열 `subject_code`, FOR-S 과목코드 6자리 숫자)와 `section`(열 `section`, 강좌번호 5자리 숫자)은 가져온 수강신청확인서 값만 들어가며, 직접 추가한 수업과 이 열이 생기기 전에 저장한 수업은 빈 문자열이다. |
| `TimetableSettings` / `timetable_settings` | `semester: string \| null`, `eclassCourses: {학기: {과목명: ID}}`, 내부 `user_id: integer`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제한다. 표시 학기와 eclass 연결을 계정당 한 문서로 저장하여 모든 기기에서 공유한다. `semester`는 nullable TEXT, `eclass_courses`는 JSON TEXT(기본 `{}`), `updated_at`은 서버가 기록하는 Unix 밀리초다. 미저장 API 응답은 `{"semester":null,"eclassCourses":{}}`다. |
| 관심 종목 / `stock_watchlist` | `user_id: integer`, `position: integer`, `symbol: string` | PK `(user_id, position)`, 고유 `(user_id, symbol)`. FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 계정당 최대 50개를 표시 순서대로 전체 교체한다. |
| `ManualAccount` / `stock_accounts` | `id: number`, `user_id: integer`, `name: string` | 자동 증가 PK `id`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. `(user_id)` 인덱스. 이름은 앞뒤 공백을 뺀 1~40자이며 제어 문자는 금지한다. 계정당 최대 20개다. |
| `ManualTrade` / `stock_trades` | `id: number`, `account_id: integer`, `traded_on: string`, `symbol: string`, `side: 'buy' \| 'sell'`, `quantity: number`, `price: number`, `fee: number` | 자동 증가 PK `id`, FK `account_id → stock_accounts.id`, 계좌 삭제 시 함께 삭제. `(account_id, symbol)` 인덱스. 날짜는 `YYYY-MM-DD`, 수량·단가는 양수, 수수료는 0 이상(기본 0)이다. 금액은 종목 통화 단위다. |
| `StockRule` / `stock_rules` | `id: number`, `user_id: integer`, `kind: StockRuleKind`, `symbol: string`, `value: number`, `cash: number \| null` | 자동 증가 PK `id`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 고유 `(user_id, kind, symbol)`이라 같은 종류·같은 대상의 규칙은 하나다. `symbol`이 `''`이면 전체(보유 전체, `earningsBlackout`은 관심·보유 전체)이며 API에서는 `null`이다. `value`는 0 초과, `cash`는 `cashFloor`만 0 이상이고 나머지는 `NULL`. 계정당 50개. 상태는 저장하지 않는다. |
| 증권사 연결(사용 안 함) / `stock_broker_links` | `user_id: integer`, `broker: 'toss' \| 'kis'`, `credentials: BLOB`, `account_hint: string`, `updated_at: integer` | PK `(user_id, broker)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 증권사 계좌 연결을 거둬들이기 전에 계정이 저장한 증권사 키다. 행은 지우지 않고 그대로 두며 서버는 읽지도, 쓰지도, 복호화하지도 않는다. `credentials`는 JSON `{appKey, appSecret, account}`의 AES-256-GCM `nonce(12바이트) + ciphertext`(키 `DASHBOARD_BROKER_KEY`, 추가 인증 데이터 `stock_broker_links:<user_id>:<broker>`), `account_hint`는 계좌번호 마지막 4자리(토스는 `''`), `updated_at`은 Unix 밀리초다. |
| 일봉 / `stock_daily_candles` | `kind: 'stock' \| 'index'`, `symbol: string`, `date: string`, `open: number`, `high: number`, `low: number`, `close: number`, `volume: number` | PK `(kind, symbol, date)`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이다. `stock`은 주식 계정 전체의 관심 종목·직접 입력 보유 종목과 등급 비교군(국내 대형주 122개·S&P 100 100개, 토스), `index`는 `KOSPI`·`KOSDAQ`(토스)과 `SPX`·`COMP`·`DJI`(한투 해외지수 일봉)이다. 날짜는 시장 현지 `YYYY-MM-DD`(미국 지수는 뉴욕 날짜), 가격은 상위의 수정 가격이다. 처음 수집할 때 10년 전(또는 상장일)까지 받고 이후에는 새 봉만 더한다. 저장된 마지막 봉의 종가가 상위와 달라지면(수정주가 재계산, 사라진 봉) 그 종목 전체를 다시 받아 교체한다. 추적에서 빠진 종목의 행은 지우지 않는다. |
| 종목 일정 수집 / `stock_event_fetches` | `source: string`, `key: string`, `fetched_at: integer`, `events: string` | PK `(source, key)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이다. `source`는 `edgar`·`alphavantage`·`dart`·`datagokr`, `key`는 추적 종목 심볼 또는 시장 전체 호출(Alpha Vantage 실적 달력)의 `*`이다. `events`는 그 호출로 받은 `StockEvent[]` JSON(`name`은 빈 값, 응답할 때 채움), `fetched_at`은 마지막 성공 Unix 초다. 출처별 유효 기간(EDGAR·DART·data.go.kr 24시간, Alpha Vantage 달력 24시간·배당 7일)이 지나야 다시 받으며, Alpha Vantage는 최근 24시간에 저장된 행 수를 호출 수로 보고 20회까지만 부른다. `alphavantage-estimates`는 일정이 아니라 미국 EPS 추정치 호출의 기록이다(`events`는 빈 배열, key는 추적·비교군 미국 종목, 7일 유효): Alpha Vantage 20회에 함께 세고 그중 15회까지만 쓴다. 60일 동안 다시 받지 않은 행(추적에서 빠진 종목)은 수집 때 지운다. |
| 시장 날씨 수집 / `market_series` | `series: string`, `fetched_at: integer`, `observations: string` | PK `series`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이다. `series`는 FRED 시리즈 `T10Y2Y`·`BAMLH0A0HYM2`·`VIXCLS`·`DGS10`이고, `observations`는 마지막으로 받은 약 400일치 `MarketPoint[]`(`{date, value}`, 미국 날짜, 오래된 것부터, 값이 없는 날 `.`은 뺌) JSON, `fetched_at`은 마지막 성공 Unix 초다. 12시간 안에 받은 시리즈는 다시 받지 않는다. 실패하면 이전 행을 그대로 둔다. 응답 모양은 `MarketWeather`(`web/src/stocks/model.ts`). |
| 보조 심리 지표 / `market_sentiment` | `series: string`, `date: string`, `value: number`, `fetched_at: integer` | PK `(series, date)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이다(`market_sentiment.go`, #24). `series`는 코스피200 정규 월물 옵션 합계 `KOSPI200_CALL_VOLUME`·`KOSPI200_PUT_VOLUME`·`KOSPI200_CALL_OI`·`KOSPI200_PUT_OI`(공공데이터포털)와 `VKOSPI`(공공데이터포털), `KOSPI200_ATM_IV`(한투), FRED Cboe 시리즈 `VXNCLS`·`VXAPLCLS`·`VXAZNCLS`·`VXGOGCLS`·`VXGSCLS`·`VXIBMCLS`, ECOS 월간 `PPI_DRAM`·`PPI_FLASH`다. `date`는 그 시장의 날짜(월간은 그달 1일), `fetched_at`은 마지막 기록 Unix 초다. 450일보다 오래된 행은 지운다. 풋/콜 비율은 저장하지 않고 읽을 때 같은 날 풋 ÷ 콜로 낸다. 응답 모양은 `MarketSentiment`. |
| 뉴스 헤드라인 / `stock_news` | `symbol: string`, `id: string`, `at: string`, `title: string`, `press: string` | PK `(symbol, id)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이다(`stock_news.go`, #22). `id`는 한투 뉴스 일련번호(국내 `cntt_usiq_srno`, 미국 `news_key`), `at`은 RFC 3339 UTC(한투가 주는 서울 시각을 바꾼 값), `press`는 한투가 주는 언론사·출처 이름이다. 기사 주소는 한투가 주지 않아 없다. 14일보다 오래된 행과 아무도 추적하지 않는 종목의 행은 수집마다 지운다. API는 세션 계정 추적 종목의 행만 보여 준다. 응답 모양은 `StockNewsList`. |
| 증권사 컨센서스 / `stock_consensus` | `symbol: string`, `date: string`, `source: string`, `opinion: StockOpinion \| null`, `target_price: number \| null`, `eps_12m: number \| null` | PK `(symbol, date)`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이며 일봉과 같은 대상(주식 계정 전체의 추적 종목과 등급 비교군)을 하루 한 번 저장한다. API는 세션 계정이 추적하는 종목의 행만 보여 준다. `date`는 서울 날짜(08:00 전 수집은 전날 몫), `source`는 답한 제공자(`kis` 국내, `alphavantage` 미국), `opinion`은 증권사 의견 평균을 가까운 단계로 반올림한 값, `target_price`는 증권사 목표주가 평균(원 단위 반올림), `eps_12m`은 12개월 선행 EPS 추정치이며 금액은 종목 통화다. 제공자가 시장째 다루지 않는 종목은 행이 없고, 다루는 시장인데 리포트·추정치가 없는 종목은 값이 모두 null이고 증권사 행이 없는 행으로 저장한다. 같은 `source`의 30~60일 전 행이 없는 국내 종목에는 30일 전 날짜의 행을 그날까지의 리포트로 다시 만들어 한 번 저장한다(`eps_12m`은 null: 추정치는 지난 값을 받을 수 없다). `alphavantage` 행은 Alpha Vantage EPS 추정치 한 번 호출로 그 서울 날짜와 7·30·60·90일 전 날짜에 하나씩 쓰며(그날 행이 없을 때만, 각각 그때의 평균 추정치로 만든 12개월 선행 EPS, 의견·목표주가·증권사 없음), 날짜는 서울 날짜 그대로다(08:00 기준 없음). 추적에서 빠진 종목의 행은 지우지 않는다. |
| 증권사별 의견 / `stock_consensus_brokers` | `symbol: string`, `date: string`, `broker: string`, `opinion: StockOpinion \| null`, `target_price: number \| null`, `report_date: string \| null` | PK `(symbol, date, broker)`, FK `(symbol, date) → stock_consensus`, 함께 삭제. 그날 컨센서스를 이루는 증권사별 투자의견·목표주가와 그 리포트 날짜(`YYYY-MM-DD`, 열을 추가하기 전 행은 null). |
| 컨센서스 변화 / `stock_consensus_changes` | `symbol: string`, `date: string`, `broker: string`, `field: 'opinion' \| 'target' \| 'eps'`, `direction: 'up' \| 'down'`, `from_opinion`·`to_opinion: StockOpinion \| null`, `from_value`·`to_value: number \| null` | PK `(symbol, date, broker, field)`, FK `(symbol, date) → stock_consensus`, 함께 삭제. 스냅샷을 저장할 때 같은 `source`의 직전 스냅샷과 비교해 남긴다. `broker`가 `''`이면 컨센서스(의견·평균 목표주가·EPS), 아니면 양쪽에 다 있는 증권사의 의견·목표주가다. 한쪽 값이 없거나 같으면 남기지 않는다. `opinion`은 `*_opinion`, `target`·`eps`는 `*_value` 열을 쓴다. 의견의 상향·하향은 `StockOpinion` 순서로 정한다. |
| 종목 등급 / `stock_grades` | `user_id: integer`, `symbol: string`, `date: string`, `grade: -3..3`, `score: number`, `basis: 'peers' \| 'history' \| 'universe'`, `rank: integer \| null`, `count: integer`, `factors: string` | PK `(user_id, symbol, date)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제, `STRICT`, `WITHOUT ROWID`. 계정별 기록이다: 비교 대상이 그 계정의 관심 종목·직접 입력 보유(10개보다 적으면 그 시장의 등급 비교군과 그 계정의 그 시장 종목)라 다른 계정의 종목이 등급을 움직이지 않는다. 일봉 수집이 끝날 때마다 각 추적 종목의 저장되지 않은 거래일(시장 현지 날짜)만 더하고, 이미 저장한 행은 다시 계산(`stock_grade_builds`)할 때만 고친다. 새로 추적한 종목은 최근 183일을 지금 목록 기준으로 한 번에 채운다. 추적하지 않게 된 종목의 행과 213일(183일 + 지난달 비교 30일)보다 오래된 행은 수집 때 지운다. `score`는 요인 평균의 순위(0~1, 1이 가장 우호적), `basis: 'peers'`면 추적 종목 `count`개 중 `rank`위(1위가 가장 좋음), `'universe'`면 비교군과 그 계정의 그 시장 종목 `count`개 중 `rank`위, `'history'`면 종목 자신의 지난 1년 중 `count`일과 비교한 것이고 `rank`는 NULL이다. `factors`는 `GradeFactor[]` JSON이다. 응답 모양은 `StockGrade`. 파생 자료라 `basis` 검사에 `'universe'`가 없는 예전 표는 서버 시작 때 지우고 다시 만든다(다음 수집이 모두 다시 매긴다). |
| 등급 계산 기록 / `stock_grade_builds` | `user_id: integer`, `model: integer`, `sources: string` | PK `user_id`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제, `STRICT`. 계정의 `stock_grades` 행을 마지막으로 쓸 때의 등급 계산 버전(`model`, 지금 5)과 추적 종목(비교군을 쓰는 계정은 비교군 종목도)마다 저장된 자료가 있던 요인 출처(`sources`: 종목 → `'consensus'`·`'fundamentals'`·`'fundamentals-edgar'`(EDGAR로 채운 과거 재무 지표)·`'flows'`(미국은 FINRA 공매도) 배열 JSON, 비교군 종목은 일봉이 있으면 `'candles'`도)다. 버전이 다르거나, 이 기록 없이 등급 행이 있거나(버전 1: 퀄리티·최근 실적 밸류·수급 전), 등급이 있는 종목이나 그 계정이 쓰는 비교군 종목에 기록에 없던 출처가 생기면 그 계정의 행을 모두 지우고 최근 183일을 그날까지의 자료만으로 다시 매긴다(새 종목 채우기와 같은 범위). 등급이 없는 종목의 새 출처와 사라진 출처는 다시 계산하지 않는다. |
| 재무 지표 / `stock_fundamentals` | `symbol: string`, `date: string`, `currency: 'KRW' \| 'USD'`, `price`·`shares`·`eps`·`bps`·`dps`·`foreign_rate: number \| null`, `period: string \| null`, `quote_source: string`, `statement_source: string \| null`, `statements_at: integer \| null`, `missing: string` | PK `(symbol, date)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이며 주식 계정 전체의 추적 종목과 등급 비교군을 하루 한 번 저장한다. API는 세션 계정이 추적하는 종목의 행만 보여 준다. `date`는 서울 날짜(07:00 전 수집은 전날 몫)다. 출처 값만 저장하며 금액은 종목 통화, `foreign_rate`는 상장주식 중 외국인 보유 퍼센트다. `period`는 `eps`·`bps`·`dps`를 낸 DART 사업보고서의 회계연도(미국은 null, EDGAR 행은 사업보고서 회계연도 끝 해), `statement_source`는 그 값들의 출처(`dart` 국내, `kis` 미국, `edgar`), `statements_at`은 그 값을 받은 Unix 초(7일 동안 다음 행이 다시 쓴다)다. `missing`은 null인 값마다 이유(`FundamentalReason`)를 담은 JSON 객체다. 같은 날짜를 다시 받으면(`upstream`이 있던 행) 덮어쓴다. `quote_source: 'edgar'` 행은 미국 종목의 첫 수집 행 전 거래일을 SEC EDGAR 공시로 채운 것이다(그날 전에 공시된 직전 사업보고서 EPS, BPS = 자본 × EPS ÷ 순이익, 가격은 전 거래일 종가, 상장주식수·DPS 없음). 등급(`stock_grades`)이 각 거래일 이전의 가장 최근 행을 밸류·퀄리티 요인으로 읽는다. 어느 계정도 추적하지 않고 비교군에도 없는 종목의 행과 213일(등급 183일 + 지난달 비교 30일)보다 오래된 행은 수집 때 지운다. |
| 수급 / `stock_flows` | `symbol: string`, `date: string`, `individual_net`·`foreign_net`·`institution_net`·`traded_value`·`volume`·`short_volume`·`lending_balance`·`lending_value: number \| null` | PK `(symbol, date)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이며 주식 계정 전체의 추적 국내 종목을 KRX 거래일마다 한 행 저장한다. API는 세션 계정이 추적하는 종목의 행만 보여 준다. 한투 세 시세가 자기 열만 채우고 아직 받지 않은 열은 null이다: 개인·외국인·기관 순매수 거래대금과 거래대금(원, 투자자매매동향), 거래량과 공매도 체결 수량(주, 공매도 일별추이), 대차잔고(주)와 그 금액(원, 대차거래추이). 매 수집은 각 출처의 마지막 저장일 7일 전부터 다시 받아 덮어쓴다. 223일(등급 183일 + 20거래일을 담는 40일)보다 오래된 행과 어느 계정도 추적하지 않는 종목의 행은 지운다. 등급은 등급일 전날까지의 행만 읽는다. 응답 모양은 `StockFlows`. |
| 미국 공매도 / `stock_short_volume` | `symbol: string`, `date: string`, `short_volume: number`, `total_volume: number` | PK `(symbol, date)`, `STRICT`, `WITHOUT ROWID`. 계정과 무관한 서버의 수집 기록이며 추적·비교군 미국 종목의 FINRA 일별 공매도 파일(CNMS) 값을 미국 거래일마다 한 행 저장한다: FINRA 시설(장외 거래)에 보고된 공매도 거래량과 전체 거래량(주). 미국 일봉 수집 때 채우고, 223일보다 오래된 행과 수집 대상이 아닌 종목의 행은 지운다. 등급의 미국 수급 요인('공매도 비중')이 등급일 전날까지의 행을 읽는다. |
| `ContestMark` / `contest_marks` | `id: string`(열 `contest_id`), `status: 'interested' \| 'applied' \| 'hidden'`, `updatedAt: number`(열 `updated_at`), `title: string`, `url: string`, `end: string \| null`(열 `end_at`), 내부 `user_id: integer` | PK `(user_id, contest_id)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 계정이 공모전(`Hackathon.id` = `<출처>:<상위 id>`)에 단 관심·지원함·숨김 표시다. `id`는 `^[a-z]{2,20}:.+$`이고 600바이트 이하, 계정당 최대 2000개, `updated_at`은 서버가 기록하는 Unix 밀리초다. `title`(500자 이하)·`url`(https, 1000바이트 이하)·`end`(`Hackathon.end` 형식)는 표시할 때의 공모전으로, 공모전이 끝나거나 목록에서 빠져도 관심·지원함 보기에 남기려고 저장한다. 나중에 추가되어 맨 뒤 열이며 그 전에 저장된 표시는 `''`·`null`이다. 빈 값이나 빠진 값으로 다시 저장하면 전에 저장한 값을 그대로 둔다(예전 화면이 보낸 표시가 저장된 공모전을 지우지 않게). 저장할 때마다 365일이 지난 그 계정의 표시를 지운다. 합쳐진 항목은 대표 id나 `others`의 id 중 어느 것에 달린 표시도 그 항목의 것으로 본다. |
| 공모전 추적 / `contest_seen` | `contest_id: string`, `first_seen: integer`, `last_seen: integer`, `end_at: string`, `prev_end_at: string \| null`, `end_changed_at: integer \| null` | PK `contest_id`. 계정과 무관한 서버의 기록이다. 출처를 새로 받아 올 때마다 항목을 UPSERT하며, 그 출처를 처음 추적할 때 이미 있던 항목은 `first_seen = 0`이다. `end_at`이 바뀌면 이전 값을 `prev_end_at`에, 바뀐 시각을 `end_changed_at`에 남긴다. `last_seen`이 60일 지난 행은 지운다. `Hackathon.addedAt`·`previousEnd`의 원본이다. |
| 공모전 brief / `contest_briefs` | `contest_id: string`, `requested_by: integer \| null`, `requested_at: integer`, `title: string`, `url: string`, `end_at: string \| null`, `summary_md`·`eligibility`·`deadline`·`judging`·`draft_md`·`backend`·`model: string`, `requirements`·`source_urls: string`(JSON 문자열 배열), `generated_at: integer \| null`, `stored_at: integer \| null` | PK `contest_id`, FK `requested_by → users.id`(계정 삭제 시 `NULL`). 계정과 무관하다: 한 계정이 공모전 화면에서 요청하면 모든 계정이 같은 brief를 본다. `title`·`url`·`end_at`은 요청할 때의 공모전이다. brief 열은 공모전 러너가 `PUT /api/runner/briefs`로 채우기 전에는 `''`·`'[]'`·`NULL`이고, `stored_at IS NULL OR stored_at < requested_at`이면 기다림(러너 목록에 나옴)이다. 다시 요청하면 `requested_at`을 `stored_at`보다 뒤로 둬 다시 기다림이 된다. 기다림은 최대 20개, `requested_at`이 1년 지난 행은 요청할 때 지운다. 글은 모두 남이 쓴 페이지를 읽은 모델의 출력이므로 화면은 텍스트로만 그린다(`docs/contest-runner-api.md`) |
| 러너 상태 / `runner_status` | `id: 1`, `received_at: integer`, `report: string`(검사를 통과한 `PUT /api/runner/status` 본문 JSON) | 한 행. 마지막 보고만 둔다. 30분 넘게 새 보고가 없으면 화면은 보고된 상태 대신 "<시각> 이후 보고 없음"을 보인다 |
| 러너 실행 기록 / `runner_runs` | `at: integer`, `received_at: integer`, `contest_id: string \| null`, `result: 'ok' \| 'failed' \| 'skipped'`, `backend: string`, `model: string`, `error: string` | PK `at`(실행이 끝난 시각). 상태 보고의 `lastRun`을 처음 보는 `at`일 때만 더하고 최근 20개만 남긴다 |
| Microsoft 토큰 / `microsoft_tokens` | `user_id: integer`, `refresh_token: BLOB`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 메일 위젯의 Microsoft Graph `Mail.Read` 동의. `google_tokens`와 같은 `nonce(12바이트) + ciphertext`이며 추가 인증 데이터는 `microsoft_tokens:<user_id>`다. Microsoft가 refresh token을 새로 주면 교체하고, `invalid_grant`이거나 복호화할 수 없으면 행을 지운다. |
| Gmail 토큰 / `gmail_tokens` | `user_id: integer`, `google_sub: string`, `email: string`, `refresh_token: BLOB`, `created_at: integer`, `updated_at: integer` | PK `(user_id, google_sub)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 메일 위젯이 연결한 Gmail(로그인 계정과 무관한 Google 계정 포함)의 `gmail.readonly` 동의(그 전에 연결한 행은 `gmail.metadata`). 계정당 5개까지. 같은 Gmail을 다시 연결하면 토큰·이메일을 교체한다. 암호문 형식은 `google_tokens`와 같고 추가 인증 데이터는 `gmail_tokens:<user_id>:<google_sub>`다. `invalid_grant`이거나 복호화할 수 없으면 행을 지운다. |

- 모든 계정 자료 조회·수정은 세션의 계정으로 한정한다. `todos`·`links`·`memo_sections`·`timetable_entries`의 `user_id`는 `users.id`를 참조하며 계정 삭제 시 함께 삭제한다. `NULL`인 계정 도입 전 자료는 DB에 남지만 어떤 계정에도 자동 귀속되지 않고 API에 표시되지 않는다. 이미 귀속된 자료는 변경하지 않는다.
- 링크는 비밀값을 포함하지 않는 `http`/`https` 바로가기다. Vaultwarden 로그인 정보, 토큰 포함 URL, 검색어 기록을 저장하지 않는다.
- 메모 생성 시 빈 본문으로 맨 뒤에 추가한다. 이동·삭제 시 순서를 다시 매긴다. 섹션 수정과 순서 변경은 한 트랜잭션으로 처리한다.
- 배치 문서(`DashboardLayout`)는 브라우저 저장소에만 둔다(4절 `dashboard:layout:<accountId>`). 계정별·기기별로 위젯 구성·위치·기기별 위젯 설정(`config`: 달력 보기, 식단 학사 등)이 따로이며 서버에 올리지 않는다. 시간표 표시 학기와 eclass 과목 연결은 배치가 아니라 서버의 계정별 `TimetableSettings`에 저장한다. 형식이 맞지 않는 배치 저장값은 버리고 기본 배치를 쓴다.
- 학기 묶음은 API·웹 클라이언트에서 `Timetable { semester, entries }`로 다룬다. 서버의 학기별 GET/PUT 본문은 `TimetableEntry[]`이며 학기는 경로에 있다.
- **가정:** 학기는 `{연도}-{1|2|summer|winter}`(예: `2026-2`)로 정규화한다. FOR-S 원래 코드·교시·분반·복수 요일의 변환 가능성은 확인하지 않았다. 실패한 수집을 빈 시간표로 저장하지 않는다.
- 별도 과목 마스터 테이블은 만들지 않는다. 시간표 과목의 eclass 강의실 ID는 과목 이름이 아니라 저장된 `subjectCode`·`section`으로 계산하며(`A`+연도+학기 숫자+과목코드+강좌번호), 계정 설정 `eclassCourses`의 직접 연결이 우선한다. `eclassCourses`에는 계산값과 다른 직접 연결만 남긴다.
- 캘린더 이벤트·eclass 원문·학교 로그인 정보는 SQLite에 저장하지 않는다.
- 주식 데이터는 `DASHBOARD_STOCKS_EMAIL`(소유자)과 `DASHBOARD_STOCKS_MEMBERS` 계정에만 허용한다. 사용자는 기존 `users` 계정 그대로이며 주식 전용 계정이나 역할 표는 없다. 계정별 자료(관심 종목·직접 입력 계좌와 매매·내 규칙)는 `user_id`로 나뉘고, 시장 자료(일봉·컨센서스·종목 일정 수집 기록)는 계정과 무관하게 한 벌만 저장한다. 서버 키(`TOSS_*`·`KIS_*`)는 시장 자료에만 쓰며 어떤 증권사 계좌도 읽지 않는다. 이 구분 전에 쌓인 주식 자료는 처음부터 소유자 `user_id`로 저장되어 옮길 것이 없다. 심볼은 토스 심볼을 그대로 쓰며 `^[0-9A-Z][0-9A-Z.\-]{0,11}$`에 맞아야 한다. 웹은 전송 전에 앞뒤 공백을 지우고 대문자로 바꾼다. `^[0-9][0-9A-Z]{5}$`이면 국내(`KR`·`KRW`), 그 밖은 미국(`US`·`USD`)이다.
- 내 규칙(`stock_rules`)의 상태는 브라우저(`web/src/stocks/rules.ts`)가 캐시한 보유·시세·종목 일정으로 계산하고 주식 화면에만 보여 준다. 바깥 알림(메일·디스코드·푸시)과 주문은 하지 않는다. 보유는 직접 입력 계좌의 것만 쓴다. 종목을 고른 규칙은 같은 종류의 전체 규칙보다 우선한다.
  - 손절선: 종목 전체 계좌 합산 수익률(평가손익 ÷ 매입금액)이 −`value`% 이하면 적용 중, −0.8×`value`% 이하면 근접.
  - 비중 한도: 원화 평가액 ÷ 보유 원화 평가액 합(홈 보유 표 '비중'과 같은 값)이 `value`% 이상이면 적용 중, 0.8×`value`% 이상이면 근접. 시세나 환율이 없는 보유가 하나라도 있으면 확인 불가.
  - 실적 전 매수 금지: 가장 가까운 실적 발표일(예상일 포함)까지 서울 날짜로 `value`일 이하면 적용 중, `value`+7일 이하면 근접.
  - 최소 현금 비중: 현금 ÷ (보유 원화 평가액 합 + 현금)이 `value`% 미만이면 적용 중, `value`÷0.8% 미만이면 근접.
  - 보유 자료·종목 일정을 아직 받지 못했거나 시세가 없으면 확인 불가다. 보유하지 않은 종목의 손절선·비중 한도는 정상이다.
- 직접 입력 보유는 `(traded_on, id)` 순서로 이동평균법을 적용한다. 매수 시 수량과 `수량 × 단가 + 수수료`를 더하고, 매도 시 기존 평균단가만큼 원가를 줄인다(매도 수수료는 원가에서 제외). 매 단계 수량은 소수 6자리로 맞춘다. 매매 추가·수정·삭제 뒤 어느 시점이든 매도가 보유를 넘으면 트랜잭션을 롤백하고 409 `sell exceeds holdings`를 반환한다. 수정은 이전·이후 계좌와 종목을 모두 검사한다.
- 주식 금액·수량은 JSON number이며 `changeRate`·`profitRate`는 퍼센트 값이다(`1.25 = 1.25%`, 토스 소수 비율은 ×100). 상위 숫자 문자열 파싱 실패는 해당 연동 실패다. 국내 거래일은 서울 날짜, 미국 거래일은 시각에 4시간을 더한 뉴욕 날짜다. 일봉 날짜는 원본 시각의 시장 현지 날짜를 쓴다.
- 포트폴리오 계좌 ID는 `toss:<accountSeq>`, 토스 전체 실패는 `toss`, 한투는 `kis`, 직접 입력은 `manual:<id>`다. 거래 ID는 `toss:<orderId>`, `kis:<ord_dt>:<odno>`, `kis:us:<ord_dt>:<odno>`, `manual:<id>`다. 계좌번호 전체는 보내지 않고 이름에 마지막 4자리만 표시한다.

### 위젯 배치의 하위 엔티티

| 엔티티 | 필드 | 제약 |
|---|---|---|
| `WidgetInstance` | `id: string`, `type: string`, `config: Record<string, unknown>` | `id`는 문서 내 유일한 UUID, `type`은 등록 키. `config`에는 표시 옵션·리소스 참조만 두며 비밀값은 넣지 않는다. |
| `GridItem` | `i: string`, `x: number`, `y: number`, `w: number`, `h: number` | `i = WidgetInstance.id`. 좌표는 0 이상 정수, 크기는 양의 정수. 화면 너비 구간별 같은 `i`는 한 번만 등장한다. |

`layouts`의 키는 `lg`, `md`, `sm` 같은 화면 너비 구간이다. 구간별 격자 열 수는 `web/src/lib/layout.ts`(`COLS`), 최소 크기는 웹 위젯 레지스트리가, 저장된 배치가 없을 때의 기본 배치(순서·크기)는 `web/src/lib/layoutConfig.ts`(`DASHBOARD_LAYOUT`)가 정한다. 알 수 없는 위젯 종류는 문서에서 삭제하지 않고 해당 자리만 비활성 표시한다.

## 4. 브라우저의 로컬 설정과 캐시

브라우저 로컬 저장소는 각 프로필별 저장소이며 비밀 저장소나 동기화 DB가 아니다.

| 키 | 값 | 원본·용도 |
|---|---|---|
| `dashboard:settings` | `Settings { weatherLocation: GeoLocation \| null, hackathonFilter: HackathonFilter }` | 기기별 날씨 좌표(권한을 받은 현재 위치 또는 수동 입력)와 해커톤 위젯·화면이 같이 쓰는 필터. 서버에 올리지 않는다. `hackathonFilter`가 없거나 형식이 틀리면 기본값(숨긴 출처 없음, 온라인 포함, `KR:서울`·`KR:경기`·`KR:인천`, 무료만 끔, 이벤트·모집 숨김)을 쓰고, 알 수 없는 출처·형식이 틀린 장소 값은 버린다. 예전 `calendarViews`가 있으면 해당 달력 위젯의 `config.view`(`'month'`/`'agenda'`)로 옮기고, 새 배치 저장이 성공한 뒤에만 지운다. |
| `dashboard:account` | `Account { id: number, email: string } \| null` | 마지막으로 확인한 로그인 계정. 오프라인 표시용이며 서버 인증을 대신하지 않는다. |
| `dashboard:cache:links` | `Cached<Link[]>` | 서버 링크 목록. 오프라인 시작화면에서도 사용한다. |
| `dashboard:cache:memo` | `Cached<MemoSection[]>` | 서버 메모 목록. 오프라인에는 마지막 저장본을 읽는다. |
| `dashboard:cache:todos` | `Cached<Todo[]>` | 서버 할 일 목록(`GET /api/todos`, id 순). 할 일 위젯이 먼저 표시하고 기기 사이 공유는 서버가 기준이다. |
| `dashboard:layout:<accountId>` | `DashboardLayout` | 이 계정·기기의 대시보드 배치와 위젯 설정. 서버에 올리지 않는다. 로그아웃·계정 전환에도 보존한다. |
| `dashboard:layout` | `DashboardLayout` | 계정 도입 전 기기 배치. 그 기기에서 처음 로그인한 계정의 배치로 이전한다. 기존 계정 배치는 덮어쓰지 않으며, 계정 배치가 이미 있거나 저장에 성공했을 때만 원본을 지운다. 저장 실패 시 원본을 유지한다. 예전 서버 배치 캐시(`dashboard:cache:layout`)도 먼저 이 키로 이전한다. |
| `dashboard:cache:calendar` | `Cached<CalendarEvent[]>` | 로그인한 계정의 Google Calendar `primary` 일정. |
| `dashboard:cache:timetable:<semester>` | `Cached<Timetable>` | 학기별 서버 시간표. 다른 학기 위젯의 데이터·오류·갱신 시각과 분리한다. |
| `dashboard:cache:timetableSettings` | `Cached<TimetableSettings>` | 계정 공통 표시 학기·eclass 과목 연결의 읽기용 사본. 원본은 `GET/PUT /api/timetable-settings`이며 갱신 대상 이름은 `timetableSettings`다. |
| `dashboard:cache:weather` | `Cached<Weather>` | Open-Meteo 직접 조회. 위치를 바꾸면 이전 위치 캐시는 초기화한다. |
| `dashboard:cache:weatherOrigin` | `GeoLocation \| null` | 날씨 캐시의 좌표와 설정이 일치하는지 확인한다. |
| `dashboard:cache:meals:<dorm>` | `Cached<DormMenu>` | `kb`·`sunglim`·`surim`별 이번 주 식단. 각 생활관의 데이터·오류·갱신 시각을 별도로 보존한다. |
| `dashboard:cache:stocksWatchlist` | `Cached<string[]>` | 계정의 관심 종목 심볼을 표시 순서대로 보관한다. |
| `dashboard:cache:stocksQuotes` | `Cached<StockQuote[]>` | 관심 종목 시세. 시세가 없거나 상장 중이 아닌 종목은 빠진다. |
| `dashboard:cache:stocksIndices` | `Cached<MarketIndex[]>` | 국내·미국 지수 5개와 항목별 연동 오류, 스파크라인 종가. `history`가 없는 이전 형식의 저장값은 버린다. |
| `dashboard:cache:stocksPortfolio` | `Cached<Portfolio>` | 직접 입력 보유와 원/달러 환율. 증권사 계좌가 든 이전 형식의 저장값은 버린다. |
| `dashboard:cache:stocksTrades` | `Cached<StockTradeList>` | 직접 입력 전체 매매. 증권사 체결이 든 이전 형식의 저장값은 버린다. |
| `dashboard:cache:stocksAccounts` | `Cached<ManualAccount[]>` | 직접 입력 계좌 목록, id 순. |
| `dashboard:cache:stocksEvents` | `Cached<StockEventList>` | 관심 종목·보유 종목의 실적 발표·배당 기준일·보호예수 해제 일정과 출처 상태. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:stocksWeather` | `Cached<MarketWeather>` | 시장 날씨(FRED 네 지표, 신호 수, 날씨, 수집 상태). 홈의 시장 날씨 카드·미국 10년물 카드와 종목 탭 상단 띠가 함께 쓴다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:stocksGrades` | `Cached<StockGradeList>` | 세션 계정 추적 종목의 최신 등급. 홈 보유 표의 등급 열, 관심 종목 순위·분포 막대, 종목 탭의 등급 배지·종합 등급 카드가 함께 쓴다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:stocksRules` | `Cached<StockRule[]>` | 세션 계정의 내 규칙, id 순. 홈 '내 규칙 감시', 보유 표 '변화·경고' 열, 종목 탭 '내 보유 · 규칙'이 함께 쓴다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:crypto` | `Cached<CryptoTicker[]>` | 화면의 코인 위젯 전체가 보여 주는 업비트 마켓의 시세를 한 번에 받은 것. 위젯마다 `config.markets`(최대 20개, 없거나 잘못되면 `KRW-BTC`·`KRW-ETH`·`KRW-XRP`)에 있는 마켓만 표시한다. 공개 시세라 계정 캐시가 아니다. |
| `dashboard:cache:economy` | `Cached<EconomyIndicator[]>` | ECOS 100대 통계지표 전체. 위젯은 `config.names`(지표 이름 배열)에 있는 것만 표시하며, 없으면 이름에 `기준금리`·`원/달러`·`소비자물가지수`·`국고채`가 들어간 첫 지표를 고른다. 공개 통계라 계정 캐시가 아니다. |
| `dashboard:cache:hackathons` | `Cached<HackathonList>` | 서버가 모은 해커톤·대회 목록. 위젯과 `#/hackathons` 화면이 `settings.hackathonFilter`로 걸러 보여 주며, 캐시가 오래됐을 수 있어 끝난 항목(`end`가 지난 것)은 표시할 때 다시 뺀다. 공개 자료라 계정 캐시가 아니다. `targets`·`others`·`addedAt`·`previousEnd`가 없는 예전 모양의 저장값은 버리고 미수집으로 시작한다. |
| `dashboard:cache:contestMarks` | `Cached<ContestMark[]>` | 계정의 공모전 표시(`GET /api/contest-marks`, `updatedAt` 내림차순). 화면이 표시를 먼저 반영하고 `PUT`이 성공하면 다시 받으며, 실패하면 되돌린다. 계정 캐시다. `title`·`url`·`end`가 없는 예전 모양의 저장값은 버리고 다시 받는다. |
| `dashboard:contests:seenAt` | `number \| null` | 이 기기의 `#/hackathons` 화면에 마지막으로 보인 목록의 `fetchedAt`, Unix 밀리초. 화면은 열 때의 값을 기준으로 `addedAt`이 이보다 큰 항목을 `새 공고`로 보이고, 목록이 보일 때마다 그 `fetchedAt`으로 올린다(내리지 않음). 새로 받기가 실패하거나 끝나기 전에 떠나면 그 뒤에 서버가 본 공고는 다음 방문에도 새 공고다. 위젯은 읽기만 한다. 서버에 올리지 않는다. |
| `dashboard:mailAccounts:<accountId>` | `MailAccount[]` | 이 계정·기기의 메일 위젯 계정 목록(표시 순서). 서버에 올리지 않으며 로그아웃·계정 전환에도 보존한다. `gmail`은 서버에 연결된 Gmail마다 하나(`username` = `GmailAccount.id`, 중복 없음, 5개까지), `microsoft`는 하나까지, `naver`·`imap`은 합쳐 10개까지다. 메일 화면은 열 때 `GET /api/mail/gmail`에 있는데 목록에 없는 Gmail을 추가한다. 형식이 틀린 항목은 버린다. 비밀번호를 넣지 않는다. |
| `dashboard:cache:mail:<mailAccountId>` | `Cached<MailBox>` | 메일 계정 하나의 받은편지함 요약. 계정 캐시이며 메일 계정을 삭제하면 그 키도 지운다. |
| IndexedDB `dashboard-mail` | 저장소 `keys`: `'main' → CryptoKey`(AES-GCM 256, `extractable: false`), 저장소 `secrets`: `<mailAccountId> → { iv: Uint8Array(12), data: ArrayBuffer }` | `naver`·`imap` 앱 비밀번호의 암호문. 원문은 `POST /api/mail/imap` 직전에만 복호화한다. 메일 계정을 지우면 함께 지우고, 키가 없거나 복호화에 실패하면 그 계정은 `비밀번호를 다시 입력` 상태다. 로그아웃해도 지우지 않는다. |

`Todo`는 3절의 기존 서버 엔티티를 그대로 캐시하며 브라우저 전용 엔티티를 따로 두지 않는다. 할 일 위젯은 추가(`POST`), 완료 전환(`PATCH`), 삭제(`DELETE`)를 서버에 먼저 반영하고 성공한 뒤 `todos` 캐시를 다시 받는다.

계정이 바뀌거나 로그아웃·401 응답이 발생하면 계정 캐시(`links`·`memo`·`todos`·`calendar`·`timetable`·`timetable:*`·`timetableSettings`·`stocksWatchlist`·`stocksQuotes`·`stocksIndices`·`stocksPortfolio`·`stocksTrades`·`stocksAccounts`·`stocksEvents`·`stocksWeather`·`stocksGrades`·`stocksRules`·`contestMarks`·`mail:*`)를 지운다. 아직 메모리에 등록되지 않은 학기 키도 삭제하고, 초기화 전에 시작한 갱신은 이후 계정 캐시에 결과나 오류를 쓰지 않는다. 날씨·식단·설정·계정별 배치·메일 계정 목록과 앱 비밀번호는 유지한다. 네트워크 실패로 로그인 상태를 확인할 수 없을 때는 저장된 계정과 캐시를 유지한다.

기존 위젯 `config.semester`·`config.eclassCourses`는 계정 설정을 조회한 뒤에만 이전한다. 계정 설정이 비어 있으면 유효한 기기 설정을 서버에 저장하고 갱신한 뒤 배치에서 옛 키를 지운다. 계정 설정이 이미 있으면 서버 값을 우선하고 옛 키만 지운다. 저장 실패 시 옛 설정을 유지한다.

기존 단일 시간표·식단 캐시는 그 값의 학기·생활관 키로 이전한다. 저장 실패 시 유효한 원본은 남겨 재시도할 수 있게 한다. 자동 갱신은 계정의 시간표 표시 학기, 현재 배치의 식단 대상, 화면에 마운트된 위젯의 명시적 대상을 합쳐 중복을 제거한다. 아직 배치를 저장하지 않은 기본 위젯과 최초 조회가 실패한 대상도 재시도한다.

### 캐시 상태 계약

`Cached<T> = { data: T | null, fetchedAt: number | null, error: CacheError | null }`, `CacheError = { message: string, at: number }`.

- 최초 상태는 세 필드 모두 `null`이다. 성공한 빈 배열은 `data: []`이며 미수집 상태와 다르다.
- 성공하면 데이터와 **마지막 성공 시각**을 교체하고 오류를 지운다. 실패하면 기존 데이터·성공 시각을 보존하고 오류·오류 시각만 갱신한다.
- 같은 키 갱신은 순서대로 실행하고, 서로 다른 키는 독립적으로 처리한다.
- 오류 메시지는 고정된 사용자용 설명으로 정규화한다. 응답 원문, 요청 헤더, 쿠키, OAuth 코드·토큰을 캐시에 기록하지 않는다. 현재 캐시 함수는 전달된 오류 메시지를 그대로 저장하므로 앞으로의 source가 정규화를 책임진다.
- 학교 연동은 미구현이다. 실제 응답 확인 후 실패 시 기존 스냅샷을 보존하도록 설계한다.
- 위치 변경·연동 해제 같은 명시적 초기화는 해당 키의 갱신과 직렬화한다. 이전 설정에서 시작한 요청이 초기화 뒤의 캐시를 덮어쓰지 않게 하며, 새 위치 조회가 실패하면 이전 위치를 대신 표시하지 않는다.

### 브라우저 전용 엔티티

| 엔티티 | 필드와 형식 | 식별·의미 |
|---|---|---|
| `GeoLocation` | `name: string`, `latitude: number`, `longitude: number` | 사용자가 설정한 표시명과 좌표. 자동 위치 권한을 기본 요구하지 않는다. |
| `Weather` | `location: string`, `current: CurrentWeather`, `daily: DailyForecast[]` | 설정 위치의 날씨 스냅샷. `location`은 표시용 이름이다. |
| `CurrentWeather` | `time: string`, `temperature: number`, `weatherCode: number`, `windSpeed: number` | 관측·예보 시각은 RFC 3339, 단위는 °C·km/h, 날씨는 WMO 코드다. |
| `DailyForecast` | `date: string`, `weatherCode: number`, `min: number`, `max: number`, `precipitationProbability: number` | 날짜별 예보. 온도 °C, 강수확률 %. |
| `CalendarEvent` | `id: string`, `title: string`, `start: string`, `end: string`, `allDay: boolean`, `location?: string` | 일정 한 건(반복 일정은 인스턴스별). 종일이면 `start`·`end`는 `YYYY-MM-DD`(`end`는 포함하지 않는 날), 아니면 RFC 3339. 서버가 Google API에서 조회해 `GET /api/calendar/events`로 주며 SQLite에 저장하지 않는다. 브라우저 캐시 키는 `calendar`. |
| `CalendarEventInput` | `title: string`, `start: string`, `end: string`, `allDay: boolean`, `location: string` | `POST /api/calendar/events`·`PATCH /api/calendar/events/{id}` 본문. 시간 형식은 `CalendarEvent`와 같고(종일 `end`는 포함하지 않는 날), 웹은 시간 일정을 브라우저 시간대 오프셋이 붙은 RFC 3339로 보낸다. 빈 `location`은 장소를 지운다. 수정은 이 다섯 값만 바꾼다. |
| `DormMenu` | `dorm: 'kb' \| 'sunglim' \| 'surim'`, `week: string`, `days: DormMenuDay[]` | 생활관(KB·성림·수림학사) 한 곳의 한 주 식단. `week`는 사이트 표기(예: `2026년 11월 2주`). 서버가 `GET /api/meals`로 조회해 주며 SQLite에 저장하지 않는다. 브라우저 캐시 키는 `meals`. |
| `DormMenuDay` | `date: string`, `breakfast: string[]`, `lunch: string[]`, `dinner: string[]` | `date`는 `YYYY-MM-DD`, 월요일부터 일요일 순. 메뉴는 사이트의 쉼표 구분 항목이며 비어 있으면 `[]`. |
| `StockCurrency` | `'KRW' \| 'USD'` | 종목 가격·금액·수수료의 통화. |
| `StockInterval` | `'day' \| 'week' \| 'month'` | 일·주·월봉 집계 간격. |
| `StockBroker` | `'manual'` | 계좌·매매의 출처. 지금은 직접 입력뿐이다(증권사 계좌 연결 없음). |
| `MarketIndexCode` | `'KOSPI' \| 'KOSDAQ' \| 'SPX' \| 'COMP' \| 'DJI'` | 지원 지수 5개의 코드. |
| `StockQuote` | `symbol: string`, `name: string`, `market: string`, `currency: StockCurrency`, `price: number`, `previousClose: number \| null`, `change: number \| null`, `changeRate: number \| null`, `at: string \| null` | 최신 시세와 전일 종가 대비 등락. 등락률은 퍼센트이며 전일 종가 조회 실패 시 등락 필드는 null이다. |
| `StockCandle` | `date: string`, `open: number`, `high: number`, `low: number`, `close: number`, `volume: number` | 날짜 오름차순 OHLCV 봉. 주·월봉 날짜는 묶음의 첫 거래일이다. |
| `StockSearchResult` | `symbol: string`, `name: string`, `market: string` | 종목명·심볼 검색 결과, 최대 20개. |
| `MarketIndex` | `code: MarketIndexCode`, `name: string`, `value: number \| null`, `change: number \| null`, `changeRate: number \| null`, `at: string \| null`, `error: 'not-configured' \| 'upstream' \| null`, `history: IndexClose[]` | KOSPI·KOSDAQ·SPX·COMP·DJI 순서. 각 항목의 설정·조회 실패를 독립적으로 표시한다. `history`는 `stock_daily_candles`의 최근 92일 종가(오래된 것부터)이며, 현재 값의 거래일(국내는 `at`의 서울 날짜, 미국은 한투 최신 일봉의 뉴욕 날짜)이 마지막 저장 봉보다 늦으면 현재 값을 그 날짜로 덧붙인다. 미국 지수의 `at`은 한투가 시각을 주지 않아 null이다. |
| `IndexClose` | `date: string`, `close: number` | 지수 스파크라인의 한 점. |
| `StockHolding` | `symbol: string`, `name: string`, `currency: StockCurrency`, `quantity: number`, `averagePrice: number`, `price: number \| null`, `marketValue: number \| null`, `profitLoss: number \| null`, `profitRate: number \| null` | 계좌별 보유와 평가. 직접 입력 평균단가는 이동평균 원가/수량이며 시세가 없으면 평가 필드는 null이다. |
| `PortfolioAccount` | `id: string`, `broker: StockBroker`, `name: string`, `holdings: StockHolding[]` | 직접 입력 계좌(`id`는 `manual:<id>`). |
| `Portfolio` | `usdKrw: number \| null`, `accounts: PortfolioAccount[]` | 원/달러 환율(공용 시세)과 세션 계정의 직접 입력 계좌 목록(id 순). |
| `StockTrade` | `id: string`, `accountId: string`, `broker: StockBroker`, `date: string`, `symbol: string`, `name: string`, `side: 'buy' \| 'sell'`, `quantity: number`, `price: number \| null`, `amount: number \| null`, `fee: number \| null`, `currency: StockCurrency` | 직접 입력 매매. 거래일·id 내림차순이며 외부 주문을 실행하지 않는다. |
| `StockTradeList` | `trades: StockTrade[]` | 세션 계정의 직접 입력 전체 매매. |
| `StockEventKind` | `'earnings' \| 'dividend' \| 'lockup'` | 실적 발표·배당 기준일·의무보호예수 해제. |
| `StockEventSourceId` | `'edgar' \| 'alphavantage' \| 'dart' \| 'datagokr' \| 'toss'` | 종목 일정 출처. `toss`는 토스 상장일로 계산한 미국 신규 상장 보호예수 예상일이다. |
| `StockEvent` | `symbol: string`, `name: string`, `kind: StockEventKind`, `date: string`, `estimated: boolean`, `timing: 'pre' \| 'post' \| null`, `amount: number \| null`, `exDate: string \| null`, `shares: number \| null`, `source: StockEventSourceId` | 추적 종목 하나의 일정. `date`는 시장 현지 `YYYY-MM-DD`(국내 서울, 미국 뉴욕). `estimated`는 발표되지 않은 추정(지난해 같은 분기 공시 + 52주, 상장일 + 180일)이다. `timing`은 실적의 장 시작 전·장 마감 후, `amount`는 종목 통화의 주당 배당금, `exDate`는 미국 배당락일, `shares`는 해제 주식 수(같은 날 여러 건은 합계)다. |
| `StockEventSource` | `id: StockEventSourceId`, `status: 'ok' \| 'unconfigured' \| 'pending' \| 'failed'`, `updatedAt: string \| null` | 출처 상태. `unconfigured`는 서버 키가 없음, `pending`은 아직 받은 적 없음, `failed`는 마지막 수집에서 실패가 있었음. `updatedAt`은 그 출처의 가장 최근 성공(RFC 3339 UTC)이다. |
| `StockEventList` | `events: StockEvent[]`, `sources: StockEventSource[]` | 날짜·심볼 순 일정과 출처 다섯 개(`edgar`, `alphavantage`, `dart`, `datagokr`, `toss`)의 상태. 각 시장의 오늘부터 400일 뒤까지다. Alpha Vantage 확정일이 30일 안에 있으면 같은 종목의 추정 실적일은 뺀다. |
| `StockOpinion` | `'strong-sell' \| 'sell' \| 'hold' \| 'buy' \| 'strong-buy'` | 정규화한 투자의견, 부정적인 것부터. 화면에는 적극 매도·매도·중립·매수·적극 매수로 보인다. 제공자는 증권사 표기를 이 다섯 값으로 바꿔 넘긴다. |
| `BrokerConsensus` | `broker: string`, `opinion: StockOpinion \| null`, `targetPrice: number \| null`, `reportDate: string \| null` | 증권사 하나의 최신 투자의견·목표주가(종목 통화)와 그 리포트 날짜. |
| `ConsensusSnapshot` | `date: string`, `source: string`, `opinion: StockOpinion \| null`, `targetPrice: number \| null`, `eps12m: number \| null`, `brokers: BrokerConsensus[]` | 한 서울 날짜의 컨센서스. `targetPrice`는 증권사 목표주가 평균, `brokers`는 증권사 이름 순이다. |
| `ConsensusPoint` | `date: string`, `value: number` | 저장한 12개월 선행 EPS 추정치 하나. |
| `ConsensusChange` | `date: string`, `broker: string \| null`, `field: 'opinion' \| 'target' \| 'eps'`, `direction: 'up' \| 'down'`, `from`, `to` | 직전 스냅샷 대비 변화. `broker: null`은 컨센서스 자체다. `field`가 `opinion`이면 `from`·`to`는 `StockOpinion`, 그 밖에는 number다. |
| `StockConsensus` | `symbol: string`, `currency: StockCurrency`, `configured: boolean`, `covered: boolean`, `latest: ConsensusSnapshot \| null`, `epsHistory: ConsensusPoint[]`, `changes: ConsensusChange[]` | 저장된 컨센서스. `configured`는 서버에 제공자가 있는지, `covered`는 제공자가 이 종목의 시장을 다루는지(`kis`는 국내 종목만, 제공자가 없으면 false), `latest`는 가장 최근 스냅샷(없으면 null)이다. `epsHistory`(오래된 것부터)와 `changes`(날짜 내림차순, 컨센서스 먼저, 최대 30개)는 `latest`와 같은 `source`의 `latest.date` 92일 전부터다. |
| `StockGradeValue` | `-3 \| -2 \| -1 \| 0 \| 1 \| 2 \| 3` | 7단계 등급. +3 매우 우호적·+2 우호적·+1 약간 우호적·0 중립·−1 약간 비우호적·−2 비우호적·−3 매우 비우호적. 화면 색은 board 4 규칙(우호적은 청록, 비우호적은 주황, 중립은 회색이며 가격 상승·하락 색과 섞지 않음)이다. |
| `GradeFactorId` | `'momentum' \| 'revision' \| 'value' \| 'quality' \| 'flow'` | 등급 요인. 모멘텀·어닝 리비전·밸류·퀄리티·수급 순이며 비중은 모두 같다. 차트 요인은 계산 버전 3에서 뺐다(요인 후보 비교 #53에서 모멘텀에 더하는 정보가 거의 없었음). |
| `GradeBasis` | `'peers' \| 'history' \| 'universe'` | `peers`: 세션 계정의 추적 종목끼리 비교, `universe`: 추적 종목이 10개보다 적은 계정에서 그 시장의 등급 비교군(국내 대형주 122개·S&P 100 100개)과 그 계정의 그 시장 종목 안에서 비교, `history`: 종목 자신의 지난 1년(252거래일)과 비교. |
| `GradeMetric` | `'return12m1m' \| 'earningsYield' \| 'eps12m' \| 'epsTrailing' \| 'roe' \| 'epsRevision' \| 'targetRevision' \| 'netBuy20d' \| 'netBuy5d' \| 'shortShare20d' \| 'shortShare5d'` | 요인 계산에 쓴 값. `eps12m`·`epsTrailing`(종목 통화)만 금액이고 나머지는 비율(`0.12 = 12%`)이다. 미국 종목의 수급 요인은 `netBuy*` 대신 `shortShare20d`·`shortShare5d`(등급일 전 20·5거래일 FINRA 공매도 거래량 합 ÷ 거래량 합, 낮을수록 좋게 봄)다. 미국 `eps12m`은 Alpha Vantage 평균 추정치로 만든다. |
| `GradeFactor` | `id: GradeFactorId`, `status: 'ok' \| 'accumulating' \| 'no-data' \| 'no-source'`, `percentile: number \| null`, `basis: GradeBasis \| null`, `metrics: Partial<Record<GradeMetric, number>>`, `remaining: number \| null`, `waitFor: 'history' \| 'input' \| null` | 요인 하나. `ok`일 때만 `percentile`(0~1, 1이 가장 우호적)·`basis`가 있다. `metrics`는 그날 값을 계산했으면 있고, 값은 있지만 순위를 아직 못 매기는 `accumulating`(`waitFor: 'history'`)에도 있다(이 변경 전에 저장한 행은 `ok`에만 있다). `accumulating`은 자료가 쌓이는 중이며 `remaining`일 더 필요하다(다음 조건까지만 센다). `waitFor: 'history'`는 값은 있으나 자기 지난 값이 60거래일 치 모여야 순위를 매김(거래일), `'input'`은 값을 내는 입력 이력이 모자람(어닝 리비전은 첫 컨센서스 스냅샷이 30일이 될 때까지의 달력 일수, 모멘텀 일봉 253개·수급 20거래일은 거래일)이다. 그 밖의 상태에서 둘은 null이고, 이 필드가 생기기 전에 캐시한 등급에는 없을 수 있다. `no-data`는 이 종목에 그날 값이 없음, `no-source`는 서버에 이 종목의 출처가 없음(Alpha Vantage 추정치를 아직 받지 않은 미국 종목의 어닝 리비전; 버전 5 전 행은 미국 수급도, 버전 1 행은 퀄리티와 국내 종목 수급도)이며 추정해 채우지 않는다. 모멘텀 `return12m1m`(12개월 전 → 1개월 전 종가 수익률, 일봉 253개 필요), 밸류 `earningsYield`(EPS ÷ 종가; 45일 안의 컨센서스 12개월 선행 EPS가 있으면 그것과 `eps12m`, 없으면 10일 안의 재무 지표 최근 실적 EPS와 `epsTrailing`), 퀄리티 `roe`(10일 안의 재무 지표 EPS ÷ BPS, BPS ≤ 0이면 없음), 어닝 리비전 `epsRevision`·`targetRevision`(최근 스냅샷과 30~60일 전 같은 출처 스냅샷의 EPS·평균 목표주가 변화율, 있는 것의 평균), 수급 `netBuy20d`(등급일 전 20거래일의 외국인+기관 순매수 합 ÷ 거래대금 합; 가장 최근 날이 10일 안이고 20거래일이 40일 안에 있어야 함)와 표시용 `netBuy5d`(같은 계산, 5거래일), 미국은 같은 창의 공매도 비중 `shortShare20d`·`shortShare5d`. |
| `GradePoint` | `date: string`, `grade: StockGradeValue` | 한 거래일의 등급. |
| `StockGrade` | `symbol: string`, `date: string`, `grade: StockGradeValue`, `score: number`, `basis: GradeBasis`, `rank: number \| null`, `count: number`, `nextUp: number \| null`, `fallBelow: number \| null`, `monthAgo: GradePoint \| null`, `direction: 'up' \| 'down' \| 'same' \| null`, `factors: GradeFactor[]`, `preview: boolean` | 한 종목의 최신 등급. `factors`는 항상 5개(`GradeFactorId` 순). 요인이 하나만 있어도 등급이 나오므로 모멘텀만 있는 종목(예: 재무 지표가 아직 쌓이는 미국 종목)도 그 요인 하나로 등급을 받는다. `score`가 상위 5%(≥0.95)면 +3, 20%(≥0.80) +2, 40%(≥0.60) +1, 60%(≥0.40) 0, 80%(≥0.20) −1, 95%(≥0.05) −2, 그 밖은 −3이다. 히스테리시스: 올라갈 때는 구간 하한(`nextUp`, 예: +1은 0.60)에 닿으면 바로 오르고, 내려갈 때는 하한보다 0.05 낮은 `fallBelow`(예: +1은 0.55; −2는 하한 0.05의 절반인 0.025) 아래로 떨어져야 한 단계씩 내려간다. `monthAgo`는 `date` 30일 전 이전의 가장 최근 등급, `direction`은 그것과 비교한 방향이다(없으면 둘 다 null). `preview`가 false면 저장된 추적 종목의 등급이다. true면 세션 계정이 추적하지 않는 종목을 요청 때 그 계정의 추적 종목과 함께 비교해 계산한 등급으로, 가장 최근 거래일 하나뿐이고 지난 등급이 없어 히스테리시스 없이 점수 구간으로 매긴다(`fallBelow`는 그 구간 하한, `monthAgo`·`direction`은 null). `count`에는 그 종목도 들어간다. |
| `StockGradeOne` | `symbol: string`, `grade: StockGrade \| null` | 한 종목의 등급. 추적 종목은 저장된 최신 등급, 그 밖은 `preview` 등급. 등급을 낼 수 없으면(일봉 253개 미만 등) null. |
| `StockGradeList` | `grades: StockGrade[]` | 세션 계정 추적 종목의 최신 등급. 등급·점수 내림차순, 같으면 심볼 순이다. 등급이 아직 없는 종목(일봉이 모이기 전)은 빠진다. |
| `StockGradeHistory` | `symbol: string`, `points: GradePoint[]` | 한 종목의 최근 183일 등급(오래된 것부터). |
| `FundamentalField` | `'price' \| 'shares' \| 'marketCap' \| 'eps' \| 'bps' \| 'dps' \| 'per' \| 'pbr' \| 'dividendYield' \| 'roe' \| 'foreignRate'` | 재무 지표 스냅샷의 값 이름. |
| `FundamentalReason` | `'not-configured' \| 'not-covered' \| 'not-applicable' \| 'no-data' \| 'deficit' \| 'impaired' \| 'upstream'` | 값이 null인 이유: 출처 키 없음, 출처에 없는 종목(DART corp_code 없음, 한투 시세 없음), 시장에 없는 값(미국 외국인 지분율), 출처에 값 없음(펀드 EPS, 사업보고서 없음), EPS ≤ 0(PER 없음), BPS ≤ 0(PBR·ROE 없음), 출처 실패(이전 값도 없음). 계산 값은 입력 값의 이유를 물려받는다. |
| `FundamentalsSnapshot` | `date: string`, `currency: StockCurrency`, `price`·`shares`·`marketCap`·`eps`·`bps`·`dps`·`per`·`pbr`·`dividendYield`·`roe`·`foreignRate: number \| null`, `period: string \| null`, `quoteSource: string`, `statementSource: string \| null`, `missing: Partial<Record<FundamentalField, FundamentalReason>>` | 한 서울 날짜의 재무 지표(종목 통화). `marketCap` = 가격 × 주식수, `per` = 가격 ÷ EPS, `pbr` = 가격 ÷ BPS, `dividendYield` = DPS ÷ 가격 × 100, `roe` = EPS ÷ BPS × 100을 서버가 읽을 때 계산한다. `dividendYield`·`roe`·`foreignRate`는 퍼센트다. null인 값은 모두 `missing`에 이유가 있고, 값이 있으면 없다. |
| `StockFundamentals` | `symbol: string`, `currency: StockCurrency`, `configured: boolean`, `tracked: boolean`, `latest: FundamentalsSnapshot \| null` | 저장된 재무 지표. `configured`는 서버에 한투 키가 있는지(수집기가 도는지), `tracked`는 세션 계정이 관심·보유 종목으로 추적하는지, `latest`는 가장 최근 스냅샷(추적하지 않거나 아직 없으면 null)이다. |
| `InvestorFlowWindow` | `days: number`, `from: string`, `to: string`, `individual`·`foreign`·`institution`·`tradedValue: number` | `from`~`to`의 `days`거래일 동안 개인·외국인·기관 순매수 거래대금과 거래대금 합(원). |
| `ShortSaleWindow` | `days: number`, `from: string`, `to: string`, `volume: number`, `shortVolume: number`, `share: number \| null` | `days`거래일의 거래량·공매도 체결 수량 합(주)과 공매도 비중(퍼센트, 거래량이 0이면 null). |
| `LendingBalance` | `date: string`, `balance: number`, `value: number \| null`, `change5d`·`change20d: number \| null` | 가장 최근 대차잔고(주, `value`는 원)와 5·20거래일 전 잔고 대비 변화(주; 그만큼 앞선 잔고가 없으면 null). |
| `StockFlows` | `symbol: string`, `configured: boolean`, `covered: boolean`, `tracked: boolean`, `investors: InvestorFlowWindow[]`, `shortSales: ShortSaleWindow[]`, `lending: LendingBalance \| null` | 저장된 수급. `configured`는 서버에 한투 키가 있는지, `covered`는 출처가 있는 시장인지(국내 종목만), `tracked`는 세션 계정이 추적하는지다. 창은 행이 다 찬 5·20거래일 것만 짧은 것부터 오고, 미국 종목이거나 추적하지 않거나 아직 행이 없으면 비어 있다. 날짜는 서울 거래일이다. |
| `SentimentSourceId` | `'datagokr-options' \| 'datagokr-index' \| 'kis' \| 'fred' \| 'ecos'` | 보조 심리 지표 출처: 금융위원회 파생상품시세정보·지수시세정보, 한투, FRED, ECOS. |
| `SentimentStatus` | `'ok' \| 'unconfigured' \| 'unregistered' \| 'pending' \| 'failed'` | 출처 상태: 정상, 키 없음, 공공데이터포털 활용신청 미승인('신청 대기'), 서버 시작 뒤 아직 수집 전, 마지막 수집 실패(저장값은 그대로 보냄). |
| `SentimentSource` | `id: SentimentSourceId`, `status: SentimentStatus`, `updatedAt: string \| null` | `updatedAt`은 서버 시작 뒤 마지막 성공 수집(RFC 3339). |
| `SentimentIndicator` | `id: 'putCallVolume' \| 'putCallOpenInterest' \| 'vkospi' \| 'atmIv' \| 'vxn' \| 'dram' \| 'flash' \| 'stockIv'`, `source: SentimentSourceId`, `series: string`, `symbol: string \| null`, `history: MarketPoint[]` | 지표 하나의 저장된 점(오래된 것부터, 일별 92일·월별 450일). 마지막 점이 현재 값이다. `symbol`은 `stockIv`(Cboe 종목 VIX)일 때만 있다. |
| `MarketSentiment` | `sources: SentimentSource[]`, `indicators: SentimentIndicator[]` | `GET /api/stocks/sentiment`. 등급에 쓰지 않는 참고 지표다. `indicators`는 고정 7개 순서 뒤에 세션 계정이 추적하는 미국 종목 중 Cboe 종목 VIX가 있는 것의 `stockIv`. |
| `StockNewsItem` | `id: string`, `symbol: string`, `name: string`, `title: string`, `press: string`, `at: string` | 한투 뉴스 제목 하나. 링크는 없다. `name`은 종목 이름(없으면 심볼). |
| `StockNewsList` | `configured: boolean`, `tracked: boolean`, `fetchedAt: string \| null`, `items: StockNewsItem[]` | `GET /api/stocks/news`. `configured`는 서버에 한투 키가 있는지, `tracked`는 물은 종목을 세션 계정이 추적하는지(전체 목록이면 true), `fetchedAt`은 나열한 종목의 가장 오래된 마지막 수집(하나라도 아직이면 null)이다. 최신순. |
| `PerHorizon<T>` | `[T, T, T]` | 백테스트 보유 기간 1·2·3개월(21·42·63거래일)마다 값 하나. |
| `BacktestGrade` | `grade: StockGradeValue`, `count: PerHorizon<number>`, `mean: PerHorizon<number \| null>`, `excess: PerHorizon<number \| null>`, `hit: PerHorizon<number \| null>` | 백테스트에서 한 등급의 성과(비율, `0.012 = 1.2%`). `count` 관측 수, `mean` 평균 수익률, `excess` 같은 날 그냥 보유 수익률을 뺀 평균, `hit` 그냥 보유보다 나은 관측의 비율. 관측이 없으면 null. |
| `BacktestScale` | `steps: 7 \| 5`, `grades: BacktestGrade[]`, `ordered: PerHorizon<boolean \| null>`, `spread: PerHorizon<number \| null>` | 한 등급 체계의 결과. `grades`는 좋은 등급부터 모든 단계(5단계는 ±3을 ±2에 합친다). `ordered`는 관측 20번 이상인 등급들의 `excess`가 좋은 등급부터 엄격히 내려가는지(그런 등급이 셋 미만이면 null), `spread`는 그 등급들 중 맨 위와 맨 아래의 `excess` 차이. |
| `GradeBacktest` | `from: string`, `to: string`, `symbols: number`, `rebalances: number`, `basis: GradeBasis \| 'mixed' \| ''`, `factors: GradeFactorId[]`, `horizons: PerHorizon<number>`, `hold: { count: PerHorizon<number>, mean: PerHorizon<number \| null> }`, `scales: [BacktestScale, BacktestScale]`, `recommended: 'seven' \| 'five' \| 'none' \| 'insufficient'` | 세션 계정 추적 종목의 워크포워드 등급 백테스트. 저장하지 않고 요청마다 계산한다. `from`·`to`는 첫·마지막 매수일(없으면 빈 문자열), `rebalances` 매수 횟수(21거래일마다), `factors`는 쓴 요인(`momentum`·`chart`), `horizons`는 보유 거래일, `hold`는 등급이 있는 종목 전부를 같은 비중으로 보유한 성과, `scales`는 7단계·5단계 순. `recommended`: 세 기간 중 둘 이상에서 7단계 순서가 맞으면 `seven`, 아니면 5단계가 맞으면 `five`, 둘 다 아니면 `none`, 판정할 수 없으면 `insufficient`. |
| `ManualAccount` | `id: number`, `name: string` | 서버에 저장한 직접 입력 계좌의 공개 필드. |
| `ManualTradeInput` | `accountId: number`, `date: string`, `symbol: string`, `side: 'buy' \| 'sell'`, `quantity: number`, `price: number`, `fee: number` | 직접 입력 매매 생성·수정 전체 본문. 날짜는 1990-01-01부터 서울 오늘까지, 수량은 소수 6자리 이내다. 수량·단가는 0 초과 10억 이하, 수수료는 0 이상 10억 이하다. |
| `ManualTrade` | `ManualTradeInput`의 모든 필드와 `id: number` | 저장한 직접 입력 매매. 입력 필드는 중첩하지 않고 같은 객체에 둔다. |
| `StockRuleKind` | `'stopLoss' \| 'weightCap' \| 'earningsBlackout' \| 'cashFloor'` | 손절선(평균 단가 대비 손실 %), 종목 비중 한도(%), 실적 발표 전 신규 매수 금지(일), 최소 현금 비중(%). |
| `StockRuleInput` | `kind: StockRuleKind`, `symbol: string \| null`, `value: number`, `cash: number \| null` | 규칙 생성·수정 전체 본문. `symbol`은 심볼 형식이거나 `null`(전체)이고 `cashFloor`는 항상 `null`. `value`: `stopLoss`·`cashFloor` 0 초과 100 미만, `weightCap` 0 초과 100 이하, `earningsBlackout` 1~60 정수. `cash`는 `cashFloor`만 0 이상 10조 이하의 원화, 나머지는 `null`. |
| `StockRule` | `StockRuleInput`의 모든 필드와 `id: number` | 저장한 규칙. 입력 필드는 중첩하지 않고 같은 객체에 둔다. |
| `CryptoTicker` | `market: string`, `price: number`, `previousClose: number`, `change: number`, `changeRate: number`, `tradeValue24h: number`, `at: string` | 업비트 마켓(`KRW-BTC`처럼 기준 통화가 앞, `^(KRW\|BTC\|USDT)-[A-Z0-9]{1,15}$`)의 최근 체결. 등락은 전일 종가(한국 시각 0시) 대비이고 `changeRate`는 퍼센트, 금액은 기준 통화 단위, `at`은 RFC 3339 체결 시각이다. |
| `EconomyIndicator` | `category: string`, `name: string`, `value: number \| null`, `unit: string`, `period: string` | ECOS `KeyStatisticList` 한 행. 이름으로 식별한다. 값이 비었거나 숫자가 아니면 `null`, `period`는 ECOS 주기 그대로(`YYYY`·`YYYYQn`·`YYYYMM`·`YYYYMMDD`)다. |
| `HackathonFilter` | `hiddenSources: HackathonSource[]`, `hiddenFields: ContestField[]`, `hiddenTargets: ContestTarget[]`, `online: boolean`, `places: string[]`, `freeOnly: boolean`, `showEvents: boolean` | 항목의 출처(`source`와 `others[].source`) 중 하나라도 `hiddenSources`에 없고, `fields` 중 하나라도 보이는 분야이고(`event`는 `showEvents`가 켜졌을 때, 나머지는 `hiddenFields`에 없을 때), `targets`가 비었거나 그중 하나라도 `hiddenTargets`에 없고, `freeOnly`면 `free`가 `false`가 아니며, (`online`이 켜져 있고 온라인 항목이거나, 온라인이 아니면서 나라를 아는 장소가 하나도 없거나, `places`에 맞는 장소가 있는) 항목만 보여 준다. `places`의 값은 나라 전체(`KR`, 지역 미상 장소 포함) 또는 `나라:지역`(`KR:서울`, `US:California`)이다. 숨긴 출처·분야·대상을 저장하므로 새로 추가된 출처·분야는 기본으로 보인다(`hiddenFields`·`hiddenTargets`가 없으면 `[]`, 알 수 없는 대상은 버린다). 예외로 `event`(이벤트·모집)는 `hiddenFields`에 넣지 않고 `showEvents`로 정하며, 없으면 `false`라 기본으로 숨는다. 예전 형식 `sources`는 빠진 쪽을 숨긴 출처로, 예전 `regions`(`서울` 같은 시/도 이름)는 `KR:<이름>`으로 옮기고 시/도가 아닌 이름은 버린다. |
| `HackathonSource` | `'devevent' \| 'devpost' \| 'devfolio' \| 'unstop' \| 'mlh' \| 'contestkorea' \| 'linkareer' \| 'thinkgood' \| 'allcon' \| 'wevity'` | Dev-Event(brave-people/Dev-Event README의 `대회` 항목), Devpost(온라인), Devfolio, Unstop, MLH, 콘테스트코리아(전 분야 공모전), 링커리어(대학생 공모전), 씽굿·올콘·위비티(전 분야 공모전). |
| `HackathonPeriodKind` | `'apply' \| 'event' \| 'submission'` | `start`~`end`가 접수·신청 기간(Dev-Event `접수`, 콘테스트코리아·링커리어·씽굿·올콘·위비티, 그 밖의 출처의 신청 마감), 행사 일시(Dev-Event `일시`, MLH), 제출 기간(Devpost)인지. |
| `ContestField` | `'hackathon' \| 'it' \| 'science' \| 'idea' \| 'design' \| 'etc' \| 'event'` | 공모전 분야. 해커톤·개발 대회, IT·SW·게임, 과학·공학·데이터·AI, 기획·아이디어·창업·마케팅, 디자인·영상·사진·미술·캐릭터, 그 밖의 모든 분야, 공모전이 아닌 공고(`이벤트·모집`: 댓글·구독·퀴즈 이벤트, 마라톤, 입주작가·참여기업·장학생·교육생 모집 등). `event`는 다른 분야와 함께 오지 않는다. 서버가 합친 뒤 제목에 그런 말이 있고 공모전·대회·해커톤·챌린지 같은 말이 없으면 `event`로 바꾼다(해커톤 출처 제외). |
| `ContestTarget` | `'teen' \| 'university' \| 'adult'` | 참가 대상. 청소년(초·중·고등학생 포함), 대학생(대학원생 포함), 일반인(직장인 포함). 화면에는 `청소년`·`대학생`·`일반인`, 셋 다면 `누구나`로 쓴다. |
| `HackathonAlias` | `id: string`, `source: HackathonSource`, `url: string` | 대표 항목에 합쳐진 같은 공모전(다른 출처, 또는 같은 출처의 중복 게시). `id`는 그 출처의 `Hackathon.id`, `url`은 https만. |
| `Hackathon` | `id: string`, `source: HackathonSource`, `title: string`, `url: string`, `host: string`, `online: boolean`, `places: HackathonPlace[]`, `free: boolean \| null`, `tags: string[]`, `prize: string`, `periodKind: HackathonPeriodKind`, `fields: ContestField[]`, `targets: ContestTarget[]`, `others: HackathonAlias[]`, `addedAt: number`, `previousEnd: string \| null`, `start: string \| null`, `end: string` | 모집 중이거나 곧 열리는 공모전(해커톤 포함) 한 건. 이름은 처음 해커톤만 다룰 때의 것이며 저장된 키와 맞추려고 유지한다. `id`는 `<출처>:<출처의 id 또는 url>`, `url`은 https만. `places`는 오프라인 장소(온라인 전용이거나 장소를 모르면 빈 배열), `free`는 출처가 밝히지 않으면 `null`, `prize`는 평문(없으면 `''`). `fields`는 비지 않으며 해커톤 전용 출처(Devpost·Devfolio·Unstop·MLH·Dev-Event)는 `['hackathon']`이다. `targets`는 `teen`·`university`·`adult` 순서로 중복 없이, 출처가 밝히지 않으면 `[]`, 누구나면 셋 다다. `others`는 이 항목에 합쳐진 같은 공모전(없으면 `[]`), `addedAt`은 서버가 이 공모전을 새로 알게 된 Unix 밀리초(처음 본 시각, 단 출처의 게시 시각이나 접수 시작이 그보다 7일 넘게 이르면 그 시각; 추적 시작 때 이미 있던 것은 `0`), `previousEnd`는 최근 14일 안에 `end`가 바뀌었으면 바뀌기 전 값, 아니면 `null`이다(`contest_seen`). 시각을 주지 않은 날짜는 `YYYY-MM-DD`, 시각이 있으면 `+09:00` RFC 3339이며 날짜만 있는 `end`는 그날 서울 24시까지다. 목록 자체는 서버가 조회해 주며 SQLite에 저장하지 않는다. |
| `HackathonPlace` | `country: string`, `region: string`, `label: string` | 오프라인 장소 하나. `country`는 ISO 3166-1 alpha-2(`KR`, `US`), 알 수 없으면 `''`. `region`은 한국이면 17개 시/도 짧은 이름(`서울`·`부산`·`대구`·`인천`·`광주`·`대전`·`울산`·`세종`·`경기`·`강원`·`충북`·`충남`·`전북`·`전남`·`경북`·`경남`·`제주`), 그 밖의 나라는 영어 주·도 이름(미국·캐나다 약자는 풀어 씀: `CA` → `California`), 모르면 `''`. `label`은 출처의 장소 원문(`서울 강남구`, `London, Ontario`)이다. |
| `HackathonList` | `items: Hackathon[]`, `failed: HackathonSource[]` | `end`가 이른 순, 끝난 항목 제외, 같은 공모전은 한 항목으로 합침(`others`). `failed`는 마지막 조회가 실패한 출처이며 그 출처는 서버에 남은 이전 목록(없으면 빈 목록)으로 채운다. |
| `ContestMark` | `id: string`, `status: 'interested' \| 'applied' \| 'hidden'`, `updatedAt: number`, `title: string`, `url: string`, `end: string \| null` | 3절 `contest_marks`의 API 모양. 관심·지원함·숨김 중 하나이며 숨김 표시가 있는 항목은 목록·위젯에서 빠지고 화면의 `숨김` 보기에만 보인다. 관심 항목은 위젯과 목록 맨 앞에 보인다(위젯은 `★`). 화면의 관심·지원함·숨김 보기는 필터를 무시하고(검색은 적용) 표시한 항목을 모두 보이며, 목록에서 빠진(끝났거나 출처에서 내려간) 관심·지원함 항목은 저장된 `title`·`url`·`end`로 그 보기 끝에 보인다. |
| `ContestBriefState` | `id: string`, `status: 'requested' \| 'done'`, `requestedAt: number`, `storedAt`·`generatedAt: number \| null`, `backend`·`model: string \| null` | 3절 `contest_briefs`의 요청 상태(`GET /api/contest-briefs`). 공모전 화면이 열릴 때 받으며 캐시하지 않는다. 카드의 `브리프 요청` 버튼이 유일한 요청 경로이고, 기다리는 동안은 요청 시각, 받은 뒤에는 받은 시각·백엔드·모델과 `브리프 보기`를 보인다 |
| `ContestBrief` | `id`, `summaryMd`, `eligibility`, `deadline`, `requirements: string[]`, `judging`, `draftMd`, `sourceUrls: string[]`, `backend`, `model`, `generatedAt: number`, `storedAt: number` | 저장된 brief 하나(`GET /api/contest-briefs/brief`). `브리프 보기`를 누를 때 받아 화면이 열려 있는 동안 메모리에만 둔다. Markdown은 `hackathons/briefText.ts`가 제목·목록·문단·코드·굵게·링크만 읽어 React 텍스트로 그리고(HTML 없음), 링크와 `sourceUrls`는 `http(s)`일 때만 링크다 |
| `RunnerStatus` / `RunnerRun` | 러너 보고의 필드(`backend`, `model`, `state`, `contestId`, `fallbackActive`, `fallbackReason`, `cliSignedIn`, `cliSignInExpiresAt`, `lastError`)와 `contestTitle`, `receivedAt`, `stale`, `runs: RunnerRun[]`(`at`, `contestId`, `contestTitle`, `result`, `backend`, `model`, `error`) | `GET /api/contest-runner`, 한 번도 보고가 없으면 `null`. 공모전 화면의 상태 카드가 열릴 때와 1분마다 받는다. 보고가 없으면 "아직 설정되지 않음", 30분 넘게 보고가 없으면 "<시각> 이후 보고 없음", 대체 백엔드·CLI 로그인 없음·만료(3일 전부터)는 경고로 보인다 |
| `MailProvider` | `'gmail' \| 'microsoft' \| 'naver' \| 'imap'` | Gmail(메일 전용 Google 연결, 여러 개), Microsoft(Outlook.com·M365, 별도 OAuth 연결), 네이버(`imap.naver.com`), 기타 IMAP(호스트 직접 입력). |
| `MailAccount` | `id: string`, `provider: MailProvider`, `label: string`, `host: string`, `username: string` | 이 기기에 등록한 메일 계정. `id`는 브라우저 UUID. `label`은 사용자가 입력하지 않는 표시용 메일 주소(앞뒤 공백을 뺀 1~40자, 넘으면 자름): `gmail`은 그 Gmail 주소, `naver`·`imap`은 `username`에 `@`가 있으면 그대로, 없으면 `username@<host에서 앞의 imap.·mail.을 뺀 도메인>`(예 `someone@naver.com`)이며 저장값을 읽을 때마다 다시 계산한다. `microsoft`는 주소를 받지 않으므로 `Microsoft`. `host`는 IMAP만 쓰고(`naver`는 `imap.naver.com` 고정) 그 밖은 `''`. `username`은 IMAP 로그인 이름, `gmail`은 `GmailAccount.id`, `microsoft`는 `''`. |
| `GmailAccount` | `id: string`, `email: string` | 3절 `gmail_tokens`의 API 모양. `id`는 Google 계정 id(`sub`, `^[0-9]{1,64}$`), `email`은 그 Gmail 주소. |
| `MailMessage` | `id: string`, `from: string`, `fromAddress: string`, `subject: string`, `preview: string`, `date: string \| null`, `unread: boolean`, `url: string` | 받은편지함 메시지 한 건의 요약. 본문 전체는 보내지 않는다(연 메일은 `MailBody`). `from`은 보낸 사람 이름(없으면 주소), `fromAddress`는 보낸 사람 주소(모르면 `''`), 제목이 없으면 `''`, `preview`는 본문 앞부분의 평문 한 줄(공백·줄바꿈을 한 칸으로, HTML 제거, 200자 이하, 없거나 받을 수 없으면 `''`), `date`는 RFC 3339(해석 불가 시 `null`), `url`은 웹메일에서 그 메시지를 여는 https 주소(IMAP은 `''`). 제목·이름의 MIME encoded-word는 서버가 풀어서 준다. 예전 캐시에 `fromAddress`·`preview`가 없으면 `''`로 읽는다. |
| `MailBox` | `unread: number \| null`, `messages: MailMessage[]` | 받은편지함의 안 읽은 수(모르면 `null`)와 새것부터 최대 20개. 위젯은 고른 계정(기본 모든 계정 합침)을 `date` 내림차순으로, 위젯 높이에 온전히 들어가는 줄 수만큼 보이고, `#/mail` 화면은 계정별로 모두 보인다. |
| `MailBody` | `contentType: 'text' \| 'html'`, `content: string`, `images: MailImage[]` | 메일 화면에서 연 메시지 한 건의 본문 전체. 첫 `text/html` 부분(없으면 첫 `text/plain` 부분)을 전송 인코딩·문자셋을 풀어 UTF-8로 준다. 첨부(`attachment`·파일 이름 있는 부분)는 받지 않고, 본문 부분이 없으면 `text`·`''`다. 4MiB를 넘으면 글자 경계에서 자른다. `images`는 HTML이 `cid:`로 가리키는 인라인 이미지만(최대 30개·합계 8MiB, `text`는 `[]`). 브라우저는 메일 화면이 열려 있는 동안 메모리에만 최근 30개를 두고 저장소에 쓰지 않는다. `html`은 신뢰하지 않는 마크업이라 스크립트·양식·상위 이동이 없는 `sandbox` 틀에, 이미지는 `data:`와 `GET /api/mail/image`만 허용하고 나머지 네트워크는 막는 CSP와 함께 표시한다. 기본은 메일의 배경을 지우고 어두운 글자를 밝게 바꿔 대시보드 바탕에 보이고, '원래 배경으로 보기'로 보낸 그대로(흰 바탕) 볼 수 있다. |
| `MailImage` | `contentId: string`, `contentType: 'image/png' \| 'image/jpeg' \| 'image/gif' \| 'image/webp' \| 'image/avif' \| 'image/bmp'`, `data: string` | `MailBody`의 인라인 이미지 하나. `contentId`는 꺾쇠를 뺀 Content-ID(대소문자 무시로 `cid:`와 맞춤), `data`는 표준 base64. SVG는 보내지 않는다. |
| `ImapMailRequest` | `host: string`, `username: string`, `password: string` | `POST /api/mail/imap`·`POST /api/mail/imap/messages/{uid}` 본문. 포트는 993 고정. |

시계·검색·블랙홀 모션에는 영속 엔티티가 필요 없다.

## 5. eclass 모델 — 로그인 후 응답 미확인 가정

아래 필드는 **화면용 후보 계약**이지, 확인된 ILOS API 필드나 현재 구현된 타입이 아니다. 실제 URL·선택자·페이징·식별자 범위·완료/읽음 의미를 확인하지 않았다.

| 엔티티 | 후보 필드 | 후보 식별자·관계 |
|---|---|---|
| `EclassSnapshot` | `courses: Course[]`, `notices: Notice[]`, `tasks: EclassTask[]`, `messages: EclassMessage[]` | 현재 로그인 세션에서 수집한 상태 한 묶음. |
| `Course` | `id: string`, `name: string`, `professor: string` | `id`에 ILOS 과목 키를 정규화한다는 가정. |
| `Notice` | `id: string`, `courseId: string \| null`, `title: string`, `postedAt: string`, `url: string` | 과목 공지는 `courseId → Course.id`, 전체 공지는 null이라는 가정. 원본 ID가 과목 안에서만 유일하면 과목 키와 결합한다. |
| `EclassTask` | `id: string`, `courseId: string`, `kind: assignment \| quiz \| lecture \| other`, `title: string`, `dueAt: string \| null`, `done: boolean`, `url: string` | 과목·항목 종류를 포함해 ID 충돌을 피한다. `done`은 수집한 상태이며 대시보드에서 변경하지 않는다. |
| `EclassMessage` | `id: string`, `sender: string`, `title: string`, `sentAt: string`, `read: boolean`, `url: string` | 원본 메시지 키가 있다는 가정. 본문은 저장하지 않고 원문 바로가기를 제공한다. |

- 완료·읽음 상태나 날짜가 제공되지 않을 때 `false`, 현재 시각 같은 값을 만들어 넣지 않는다. 그 경우 nullable 등으로 후보 계약을 수정하고 문서·타입을 함께 맞춘 뒤 구현한다.
- 조회만으로 읽음 처리되는 메시지 상세 요청, 제출·발송·출석 등의 상태 변경 요청은 수집 경로에서 제외한다. 메시지 요약 조회의 부작용도 구현 전에 확인해야 한다.
- 실제 샘플 없이 과목·시간표 간 FK, 학교 내부 API 경로, 로그인·세션 재발급 방식을 확정하지 않는다.

## 6. 비밀값과 OAuth 수명

| 값 | 허용 위치·읽기 방법 | 금지 위치 |
|---|---|---|
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 서버 환경변수로 주입(운영자가 ser8의 `server.env`에 설정) | 저장소의 실제 값, SQLite, 브라우저 저장소, API 응답·로그 |
| `DASHBOARD_TOKEN_KEY` | 서버 환경변수. base64로 인코딩한 32바이트 AES-256-GCM 키 | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| 서버 증권사 키(`TOSS_CLIENT_SECRET`, `KIS_APP_SECRET` 등) | 서버 환경변수(`server.env`) | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| 계좌 연결을 거둬들이기 전에 계정이 저장한 증권사 키 | SQLite `stock_broker_links.credentials`의 암호문(서버가 읽지 않음). 암호화 키 `DASHBOARD_BROKER_KEY`는 더 쓰지 않는다 | 평문 파일·DB, 브라우저 저장소, API 응답·로그 |
| Google refresh token | SQLite `google_tokens.refresh_token`의 계정별 암호문만 영속 저장 | 평문 파일·DB, 브라우저, API 응답·로그 |
| 세션 쿠키 | 브라우저의 `__Host-dashboard_session`(`Secure`·`HttpOnly`·`SameSite=Lax`, `Path=/`). DB에는 SHA-256 해시만 저장 | 쿠키 원문의 파일·DB·로그, 브라우저 로컬 저장소 |
| Google access token | 계정별 서버 메모리에서만 사용 | 파일·DB·브라우저·로그 |
| eclass·FOR-S 세션 | Firefox가 관리하는 로그인 세션을 요청에 사용. 앱이 쿠키 값을 추출·직접 보관하지 않음 | 서버 전송, 프로젝트 파일, 앱 캐시·DB·로그 |
| 학교 비밀번호·복구키 | 프로젝트가 입력·보관하지 않음. Vaultwarden/Bitwarden을 사용 | 프로젝트의 모든 저장소 |
| 메일 앱 비밀번호(네이버·IMAP) | 브라우저 IndexedDB `dashboard-mail`의 암호문(꺼낼 수 없는 키). 조회 요청 본문으로만 서버에 보내며 서버는 처리 중 메모리에만 둔다 | SQLite, 서버 파일, `localStorage`, 배치 `config`, API 응답·로그 |
| `MICROSOFT_CLIENT_SECRET` | 서버 환경변수(`server.env`) | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| Microsoft refresh token | SQLite `microsoft_tokens.refresh_token`의 암호문 | 평문 파일·DB, 브라우저, API 응답·로그 |
| Microsoft access token | 계정별 서버 메모리 | 파일·DB·브라우저·로그 |
| 증권사 access token | 서버 키·연결한 키마다 서버 메모리 | 파일·DB·브라우저·로그 |

**설계 선택:** Google 로그인은 state·PKCE를 사용하는 `/api/auth/login`·`/api/auth/callback`에서 처리한다. 로그인 범위는 `openid email https://www.googleapis.com/auth/calendar.events`(일정 읽기·쓰기)이며, 캘린더 권한 없이도 로그인할 수 있다. Gmail은 로그인과 별개의 메일 전용 동의(`/api/mail/gmail/connect`)로 연결하므로 로그인 계정이 아닌 Gmail도 붙일 수 있다. refresh token 만료·폐기, 암호화 키 교체, 또는 읽기 전용 시절의 동의로 캘린더를 읽거나 쓰지 못하면 위젯의 'Google 캘린더 연결'에서 다시 동의한다. OAuth 앱이 테스트 상태이면 refresh token이 7일 뒤 만료될 수 있다. 쿠키 원문·OAuth 코드·토큰·상위 응답 본문은 로그에 남기지 않는다.

`DASHBOARD_DB`(DB 경로)와 `DASHBOARD_WEB_DIR`(정적 파일 경로)은 비밀값이 아니다. 실제 비밀값이 든 `.env`나 발급 스크립트를 저장소에 만들지 않는다.

## 7. 남은 확인 사항

- FOR-S 시간표의 학기 코드·교시·세션 사용 가능성, eclass의 위 후보 필드·조회 부작용은 로그인 후 확인 전까지 미확인이다.
- 앱 인증은 Google 로그인과 세션 쿠키로 처리하며 tailnet 허용 기기 범위는 별도로 확인한다. 개인 메모·일정·시간표의 로컬 캐시와 SQLite는 별도 암호화를 제공하는 보관함이 아니므로 OS·브라우저 프로필 접근 통제에 의존한다.
- 배포 전 Google 웹 클라이언트의 redirect URI·캘린더 일정 범위(`calendar.events`)·테스트 사용자를 설정한다. 최초 마이그레이션 전에 DB를 백업한다.
