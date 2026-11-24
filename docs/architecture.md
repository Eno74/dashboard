# 계층·모듈 경계

이슈 #1의 계층·모듈 경계 문서다. 데이터 계약은 [데이터 모델](data-model.md)을 따른다. 아래의 목표 API와 연동 중 구현되지 않은 항목은 계획이다.

## 1. 현재 저장소와 요청의 차이

| 항목 | 확인한 현재 상태 / 설계와의 구분 |
|---|---|
| 서버 | `main.go`에 Todo, 링크, 메모, 시간표, 일정, 식단 라우트가 있다. `net/http`, 단일 `package main`, 고정 바인드 `100.88.225.5:8090`이다. |
| 영속화 | Todo, 링크, 메모와 시간표는 계정별로 embed된 `schema.sql`을 적용한 SQLite에 저장한다. 대시보드 배치는 계정별·기기별 브라우저 저장소에 둔다. DB 경로는 `DASHBOARD_DB`, 기본값은 작업 디렉터리의 `dashboard.db`다. |
| 웹 | 일반 홈페이지의 시작화면과 대시보드가 브라우저 캐시를 사용한다. 학교 연동은 아직 검증되지 않았다. |
| 스택 | Vite·React·react-grid-layout·TypeScript·Vitest와 Go SQLite 드라이버를 사용한다. |
| 운영 | `scripts/deploy.ps1`로 ser8에 배포한다('배포' 절). 네트워크 접근은 tailnet ACL, 계정 자료 접근은 Google 로그인과 세션 쿠키로 통제한다(6절). |

## 2. 책임과 의존 방향

```mermaid
flowchart LR
  UI["브라우저 홈페이지"] --> CACHE["브라우저 캐시"]
  UI -->|"같은 출처 API"| GO["Go net/http"]
  UI -->|"좌표 조회"| WEATHER["Open-Meteo"]
  UI -->|"좌표 → 장소 이름"| PLACE["BigDataCloud"]
  GO --> DB[("SQLite")]
```

- 홈페이지는 캐시를 먼저 표시하고 서버 리소스를 독립적으로 갱신한다. 저장 실패는 성공으로 표시하지 않는다.
- 서비스 워커는 정적 앱을 캐시하며 API 응답과 개인정보를 가로채지 않는다. 최초 방문은 서버 연결이 필요하다.
- WebGL2는 탭이 숨겨지면 정지하며 동작 줄이기 설정을 따른다. 일반 웹페이지는 Firefox 기본 검색엔진 API에 접근할 수 없다.
- 대시보드에서 시작화면으로 복귀할 때 검색바의 최종 도착 좌표·크기를 다음 화면의 첫 애니메이션 프레임에 전달한다. 새로고침으로 진입 좌표가 사라지거나 화면 크기가 바뀌어도, 새 시작화면의 실제 배치로 연속해서 이동한다.
- eclass 자료 수집·FOR-S 서버 직접 연동은 미구현이다. 시간표의 eclass 강의실 이동만 사용자의 브라우저 새 탭으로 제공한다. 비밀번호·쿠키를 추출하거나 서버로 전송하지 않는다.
- Google Calendar는 로그인한 계정의 `primary`를 조회하고, 달력 위젯에서 일정을 추가·수정(제목·장소·시간만)·삭제·다른 날로 이동한다. 반복 일정은 해당 회차만 바뀐다.

자체 서버의 메모·링크 저장과 FOR-S 결과 저장은 허용한다. **외부 시스템에 대한 조회 전용**이라는 제한과 구분한다.

## 3. 모듈과 연동 격리

`web/`은 홈페이지, 위젯, 브라우저 저장소 및 독립 서버·날씨 source를 포함한다. `cmd/server/`는 기존 API와 정적 파일을 제공한다. FOR-S 저장 HTML은 브라우저에서 파싱한다. eclass 강의실 이동은 `web/src/lib/eclassCourses.ts`가 맡는다. 새 탭을 먼저 `/ilos/cls/st/co/eclass_room2.acl?KJKEY=<과목 ID>…`(GET, 로그인 세션에 과목 지정)으로 보내고 0.4초 뒤 `/ilos/cls/st/submain/submain_form.acl`로 보낸다. 다른 사이트의 POST·iframe 요청은 SameSite 기본값 때문에 eclass 로그인 쿠키가 붙지 않아 직전 과목이 열리는 것을 Orca 브라우저에서 확인했고, 최상위 GET 이동으로 바꿔 과목이 정확히 열리는 것을 확인했다. 학교 로그인 세션은 그 브라우저의 eclass 쿠키뿐이며 앱은 읽지 않는다.

과목별 강의실 번호(`A`+숫자)는 가져온 시간표 항목에 저장된 과목코드·강좌번호로 자동 계산하고, 사용자가 직접 입력한 번호(번호 또는 `KJKEY=`가 들어 있는 주소)가 있으면 그것을 쓴다. 정규식에 맞는 번호만 저장·전송한다. 표시 학기와 학기별 과목명→ID 직접 연결은 계정별 `TimetableSettings`로 저장하며 같은 계정의 모든 기기에서 공유한다. 학교 로그인 세션은 공유하지 않으므로 해당 브라우저에서 eclass에 로그인해야 하며, 모바일에서도 동작한다.

- 로그인 페이지가 HTTP 200으로 와도 정상 빈 데이터로 취급하지 않는다. 응답 형식 변경·필수 필드 누락도 수집 실패다.
- 외부 조회가 메시지 읽음·출석 같은 상태를 바꾸는지 확인하고, 상태를 바꾸는 요청은 사용하지 않는다.
- 한 연동의 오류는 다른 연동으로 전파하지 않는다. 파서 테스트 자료에 개인정보·쿠키·토큰을 넣지 않는다.
- 주식 외부 연동은 증권사마다 파일 하나(`stocks_toss.go`, `stocks_kis.go`)에 격리한다. 지금 주식 기능은 분석 전용이라 두 증권사 모두 시장 자료만 조회한다. 토스증권은 시세·차트·국내 지수·환율·종목 목록, 한국투자증권은 미국 지수(현재 값과 일봉)·국내 컨센서스·재무 지표용 종목 시세·국내 수급(투자자별 매매·공매도·대차)과 미국 배당 권리만 부른다. 계좌·잔고·보유·체결·주문·조건주문 API는 어느 쪽도 부르지 않는다(두 클라이언트 모두 토큰 발급 외에는 시세 GET만 보낸다). 한 증권사가 실패해도 다른 증권사와 직접 입력 자료는 표시된다.
- 주식 자료는 둘로 나뉜다. **시장 자료**(시세·차트·지수·환율·검색·일봉·컨센서스·재무 지표·수급·종목 일정)는 서버 키(`TOSS_*`, `KIS_*`, 일정 출처 키)로 받아 주식 계정 모두가 함께 쓰며 계정과 무관하게 저장한다. 서버 키는 대시보드 사용자 누구의 계좌와도 묶이지 않는다. **계좌 자료**는 각 계정이 직접 입력한 계좌·매매(`stock_accounts`, `stock_trades`)뿐이며 항상 세션 계정 몫이다. 증권사 계좌 연결(서버 키로 계좌 읽기, 계정별 증권사 키 저장)은 거둬들였다. `/api/stocks/links` 경로가 없고, 그 전에 저장된 `stock_broker_links` 행은 지우지 않고 그대로 두되 읽거나 복호화하지 않는다. 거래·계좌 연결은 나중에 따로 만든다.
- 공용 수집기(일봉·컨센서스·재무 지표·수급·종목 일정)의 대상은 지금 주식을 쓸 수 있는 모든 계정(소유자·`DASHBOARD_STOCKS_MEMBERS`)의 관심 종목·직접 입력 보유의 합집합(`trackedSymbols`)이다. 응답은 세션 계정 자신의 추적 종목(`userTrackedSymbols`)만 쓴다.
- 일봉 수집(`stock_history.go`)은 토스나 한투가 설정되어 있을 때 서버 시작 시 한 번, 이후 시장마다 장 마감 뒤 현지 20:30(국내 서울, 미국 뉴욕; NXT·시간 외 거래가 끝난 뒤)에 돈다. 대상은 주식 계정 전체의 추적 종목(토스, 국내는 서울 수집, 미국은 뉴욕 수집), 국내 지수 `KOSPI`·`KOSDAQ`(토스, 국내 수집), 미국 지수 `SPX`·`COMP`·`DJI`(한투 해외지수 일봉 `FHKST03030100`, 한투 코드 `SPX`·`COMP`·`.DJI`, 미국 수집)이며 `stock_daily_candles`에 저장한다. 처음에는 10년 치를 받고 이후에는 마지막 저장 봉까지 앞으로만 받는다. 20:30 전의 당일 봉은 확정되지 않은 것으로 보고 저장하지 않는다. 토스 요청 간격은 종목 100ms, 지수 300ms(차트 한도 초당 20회·5회의 절반 이하)이고, 토스 429는 `Retry-After`(최대 3초)만큼 기다려 두 번까지 다시 보낸다. 한투는 한 번에 일봉 100개(종료일부터 과거로)를 주며, 짧은 간격의 연속 호출을 `EGW00201`(초당 거래건수 초과)로 거절하므로 같은 키의 모든 시세 호출을 500ms 간격으로 보낸다. 한 종목이 실패해도 나머지는 계속하며, 실패한 종목은 다음 수집 때 다시 받는다. 로그에는 시장별 종목 수·저장 행 수·실패 수만 남기고 심볼은 남기지 않는다.
- 증권사 컨센서스 수집(`stock_consensus.go`)은 투자의견·목표주가·12개월 선행 EPS 추정치를 하루 한 번 저장하고 직전 스냅샷과 비교한 변화(의견·목표주가·EPS 상향/하향)를 남긴다. 제공자는 `consensusProvider` 인터페이스(`name()`, `covers(symbol)`, `consensus(ctx, symbol)`)이며 `newStocksService`에서 `stocksService.consensus`에 넣는다. 제공자가 있을 때만 서버 시작 시 한 번, 이후 매일 서울 08:00에 돈다(08:00 전 수집은 전날 몫). 대상은 일봉과 같은 주식 계정 전체의 추적 종목 중 제공자가 다루는 종목이고, 그 날짜 스냅샷이 이미 있는 종목은 다시 묻지 않는다. 실패한 종목이 있으면 30분 뒤(다음 08:00이 더 가까우면 그때) 빠진 종목만 다시 묻는다. `GET /api/stocks/consensus`는 세션 계정이 추적하지 않는 종목이면 저장된 스냅샷이 있어도 `latest: null`로 답해, 다른 계정이 무엇을 보거나 가졌는지 드러내지 않는다. 요청 간격은 200ms(그 위에 `kisClient`의 키 전체 호출 간격 500ms·EGW00201 재시도), 한 종목이 실패해도 나머지는 계속한다. 로그에는 날짜·종목 수·저장(그중 자료 없는 종목)·미지원·실패 수만 남긴다. 토스증권 Open API(1.2.28)에는 투자의견·목표주가·추정치 API가 없다. 네이버 등 웹 페이지 수집은 하지 않는다.
- 제공자는 한국투자증권(`stock_consensus_kis.go`, `source: "kis"`)이며 `KIS_APP_KEY`·`KIS_APP_SECRET`이 있으면 켜진다. 국내 상장 종목만 다룬다: KIS Open API의 해외주식 시세 API에는 투자의견·목표주가·추정실적이 없다(`covers`가 해외 종목을 빼고, 카드는 '다루지 않는 종목'으로 표시). 종목마다 두 시세 API를 부른다.
  - 국내주식 종목투자의견(`/uapi/domestic-stock/v1/quotations/invest-opinion`, `FHKST663300C0`): 최근 90일 증권사 리포트(날짜·증권사명·의견 문구·목표주가·리포트 전일 종가, 최신순, 한 쪽 최대 100행). 증권사마다 가장 최근 리포트 하나를 쓰고 그 리포트 날짜를 `report_date`로 저장한다. 처음 넣을 때는 180일이었으나 주가가 크게 움직이면 반년 전 목표주가가 평균을 끌어올려(2026-11 005930: 180일 평균 481,136원, 22개 중 11개가 5~7월 주가 30만 원대 때 리포트) 일반적인 컨센서스 기간인 90일로 줄였다. 의견 문구(`BUY`·`매수`·`Outperform`·`중립`·`Strong BUY` 등)를 5단계로 바꾸고, 모르는 문구(`Not Rated` 등)는 의견 없음, 목표주가 0은 목표주가 없음이다. 응답의 의견 구분 코드는 같은 문구에도 값이 달라 쓰지 않는다. 카드는 평균에 든 리포트의 날짜 범위를 보여 준다.
  - 국내주식 종목추정실적(`/uapi/domestic-stock/v1/quotations/estimate-perform`, `HHKST668300C0`): 한국투자증권 리서치센터가 매월 추정하는 약 160개 종목의 연도별 실적. 투자지표(`output3`) 둘째 행이 EPS이고 값은 모두 10배로 온다. 12개월 선행 EPS는 추정 기준일(`estdate`)에 진행 중인 회계연도와 다음 회계연도의 EPS를 그 해의 남은 비율로 섞는다. 오늘이 아니라 추정 기준일로 섞으므로 값은 리서치가 추정을 고칠 때만 바뀌고, 날마다 저절로 움직이는 변화가 기록되지 않는다. 추정하지 않는 종목은 빈 열로 답해 EPS는 null이다.
  - 국내주식 증권사별 투자의견(`invest-opbysec`, `FHKST663400C0`)은 증권사 회원사 코드 하나의 전 종목 리포트를 주는 API라 종목별로는 종목투자의견과 같은 자료여서 부르지 않는다.
- 종합 등급(`stock_grades.go`, #14)은 일봉 수집이 시장마다 끝날 때(서버 시작 시 포함) 주식 계정마다 추적 종목의 저장되지 않은 거래일을 계산해 `stock_grades`에 더한다. 비교 대상은 그 계정의 관심 종목·직접 입력 보유뿐이라 등급은 계정별이며, 다른 계정의 종목이 등급을 움직이지 않는다. 외부 API는 부르지 않고 저장된 일봉·컨센서스·재무 지표·수급만 읽는다. 계산 버전(`gradeModel`)이 바뀌거나 등급이 있는 종목에 처음으로 컨센서스·재무 지표·수급 자료가 생기면(`stock_grade_builds`) 그 계정의 최근 183일을 각 날짜까지의 자료만으로 한 번 다시 매긴다.
  - 요인 다섯 개를 같은 비중으로 쓴다: 모멘텀(12개월 전 → 1개월 전 수익률)은 일봉에서, 어닝 리비전(30~60일 전 스냅샷 대비 EPS·평균 목표주가 변화)은 컨센서스에서 낸다. 차트(60일 평균·52주 고가 대비 거리의 평균)는 요인 후보 비교(#53)에서 모멘텀에 더하는 정보가 거의 없어 계산 버전 3에서 뺐다. 밸류는 이익수익률(EPS ÷ 종가)이며 45일 안의 컨센서스 12개월 선행 EPS를 쓰고, 없으면(미국 종목, 한투 리서치가 추정하지 않는 국내 종목) 재무 지표의 최근 실적 EPS를 쓴다(지표 `eps12m` 또는 `epsTrailing`으로 구분). 퀄리티는 재무 지표의 ROE(EPS ÷ BPS, BPS ≤ 0이면 없음)다. 재무 지표는 `fundamentalsSince`로 그 계정의 추적 종목 것만 읽고, 등급을 매기는 날마다 그날 이전의 가장 최근 스냅샷(10일 안)을 써서 미래 값을 쓰지 않는다. 수급은 `stock_flows`의 외국인+기관 순매수 합 ÷ 거래대금(`netBuy20d`, 5일 값 `netBuy5d`는 표시용)이며 등급을 매기는 날 **전** 20거래일만 쓴다(그날 수급은 장 마감 뒤 나오므로 실시간 등급이 볼 수 없는 값이다). 가장 최근 수급일이 10일보다 오래됐거나 20거래일이 40일 안에 없으면 `no-data`다. 컨센서스와 수급은 국내 종목만 있어 미국 종목의 어닝 리비전·수급은 `no-source`로 표시하고 추정하지 않는다. 값을 낼 입력 이력이 모자라거나(첫 컨센서스 30일, 일봉 253개, 수급 20거래일) 값은 있어도 자기 과거 비교에 쓸 지난 값이 60개가 안 되면 `accumulating`과 남은 일수(`remaining`, `waitFor`)를 남긴다. 등급에는 요인이 하나만 있어도 되므로(`gradeMinFactors = 1`), 밸류·퀄리티가 쌓이는 중인 미국 종목도 모멘텀만으로 등급이 나오고 카드는 '요인 5개 중 1개 사용'으로 보여 준다.
  - 요인마다 그날 값이 있는 추적 종목이 10개 이상이면 그 종목들 안의 백분위, 아니면 종목 자신의 지난 252거래일(값 60개 이상) 안의 백분위를 쓴다. 순위가 매겨진 요인이 있는 종목이 10개 이상이면 요인 평균을 그 종목들 안에서 다시 순위 매기고(`peers`), 그보다 적으면 요인 평균을 종목 자신의 지난 1년 요인 평균과 비교한다(`history`). 거래 정지 등으로 10일 넘게 새 봉이 없는 종목은 그날 비교에서 빠진다.
  - 점수(0~1)를 상위 5·20·40·60·80·95% 경계로 +3~−3에 나누고 히스테리시스(오를 때 경계 그대로, 내릴 때 경계 −0.05, 예: +1은 0.60에 오르고 0.55 아래에서 내림)를 직전 저장 등급에 적용한다. 자기 과거 비교는 비교 구간이 함께 움직이므로 오르거나 내리는 추세에서는 맨 위·맨 아래 등급이 5%보다 자주 나온다.
  - 저장한 날의 등급은 다시 계산할 때(위 `stock_grade_builds` 조건)만 고친다. 새로 추적한 종목은 최근 183일을 지금 목록 기준으로 한 번에 채우고, 추적을 그만둔 종목의 행과 213일보다 오래된 행은 지운다. 로그에는 계정 수·다시 계산한 계정 수·쓴 행 수·실패 수만 남기고 종목은 남기지 않는다.
  - 웹은 홈 보유 표의 등급·등급 변화 열, '관심 종목 순위'(분포 막대와 등급순 목록, '편집'으로 관심 종목 편집), 종목 탭의 등급 배지와 '종합 등급' 카드(점수·비교 기준·쓴 요인 수(5개 중)·지난달 대비·히스테리시스 경계, 요인 다섯 개를 한 줄씩: 백분위 막대·상위/하위 %·핵심 값(12개월 수익률, EPS 추정 변화, PER, ROE, 20일 순매수 비율)·좋음/보통/나쁨, 빠진 요인은 상태(자료 없음·출처 없음·쌓이는 중 (N일/N거래일 더)), 줄을 누르면 입력값 설명이나 빠진 이유, 최근 6개월 등급 띠)에 보여 준다. 색은 board 4 규칙(청록·주황, 가격 색과 분리)이다.
  - 추적하지 않는 종목도 종목 탭에서 등급을 본다(`stock_grade_preview.go`). `GET /api/stocks/grades/symbol`이 그 종목을 요청 때 세션 계정의 추적 종목과 함께 가장 최근 거래일 하루만 비교해 매긴다. 다른 계정이 추적하는 종목이면 저장된 자료를 쓰고, 아니면 그 종목 것만 Toss 일봉(약 1600일, 수집기와 같은 간격과 `marketMu`)과 한투 컨센서스·재무 지표·수급(국내)을 한 번씩 불러 메모리에만 둔다. 지금 불러온 컨센서스·재무 지표는 그 마지막 거래일 것으로 친다(추적 종목의 그날 행도 그날 아침 스냅샷을 쓴다). 결과는 계정·종목별로 30분(최대 64개) 다시 쓰고, 계산은 한 번에 하나씩 한다. 저장하지 않으므로 기록·히스테리시스·지난달 대비가 없고, 어닝 리비전은 30일 전 컨센서스가 저장돼 있어야 나온다. 추적 종목이 10개보다 적어 자기 과거와 비교하는 계정에서는 밸류·퀄리티·수급도 지난 값이 없어 순위 대신 값만 보여 준다. 컨센서스·재무 지표·수급 호출이 실패하면 그 요인만 빠진다.
- 등급 백테스트(`stock_backtest.go`, #15)는 `GET /api/stocks/grades/backtest` 요청마다 세션 계정 추적 종목의 저장된 일봉 전체로 워크포워드 검증을 계산한다. 외부 API를 부르지 않고 결과를 저장하지 않는다.
  - 매 거래일을 그날까지의 일봉만으로 등급 계산과 같은 `scoreDay`·히스테리시스로 매긴다(미래 정보 없음). 21거래일마다 등급이 있는 종목을 다음 거래일 종가에 사서 21·42·63거래일(약 1·2·3개월) 보유한 수익률을 등급별로 모은다. '그냥 보유'는 같은 날 등급이 있는 종목 전부를 같은 비중으로 보유한 수익률이고, 초과 수익은 그 차이다.
  - 관측 20번 이상인 등급이 셋 이상일 때 초과 수익이 최상 등급부터 엄격히 내려가면 그 기간의 순서가 맞다. 세 기간 중 둘 이상에서 7단계가 맞으면 `seven`, 아니면 ±3을 ±2에 합친 5단계가 맞으면 `five`, 둘 다 아니면 `none`, 판정할 등급이 없으면 `insufficient`다.
  - 컨센서스·재무 지표·수급 기록은 수집을 시작한 뒤부터뿐이므로(재무 지표는 213일, 수급은 223일만 보관) 어닝 리비전·밸류·퀄리티·수급 없이 모멘텀 하나로 등급을 매긴다. 지금 목록으로 과거를 보므로 그동안 상장 폐지된 종목은 빠진다(생존 편향). 아래 2026-11-23 결과는 차트를 빼기 전(모멘텀·차트)의 것이다.
  - 같은 계산을 서버 바이너리의 `backtest` 하위 명령(`dashboard-web-ser8-linux-amd64 backtest -db <파일> [-market KR|US|all] [-history] [-json]`)으로 DB 파일의 모든 종목에 돌린다. 파일은 읽기 전용으로 열고 서버는 띄우지 않는다. `-history`는 종목마다 자기 과거와만 비교한다(10종목 미만 목록의 방식).
  - 2026-11-23 결과(국내 대형주 122개·미국 S&P 100 100개, 2017-11~2026-10 매수 104~110번): 7단계·5단계 모두 어느 기간에도 순서가 맞지 않았다(`none`). 국내는 +3만 그냥 보유보다 1개월 +1.7%p·3개월 +4.3%p(날짜별 t≈1.9, 앞뒤 절반 모두 플러스) 앞섰다. +2~−2는 1개월에 ±0.3%p 안에서 순서 없이 섞였고, 3개월에는 +2에서 −1까지 내려가다 −2·−3에서 다시 올랐다. −3은 앞 절반 +1.8%p·뒤 절반 −0.9%p로 뒤집혀 안정된 신호가 없다. 미국은 모든 등급이 1개월 ±0.4%p 안이었다. 5단계는 깨지는 자리(가운데와 −3)를 고치지 못해 바꿀 근거가 없다. 두 요인만으로는 LightGBM을 시도할 만한 신호가 아니며, 리비전·밸류·퀄리티·수급 기록이 1년 이상 쌓인 뒤 다시 본다(재무 지표는 보관 기간을 늘려야 한다).
  - 차트를 뺀 뒤 모멘텀만으로 같은 222종목을 다시 돌린 결과(2026-11-23): +3의 그냥 보유 대비 초과는 국내 1·2·3개월 +2.0/+4.3/+6.2%p, 미국 +1.1/+2.5/+4.0%p로 모멘텀·차트 때(국내 +1.7/+2.9/+4.3%p, 미국 +0.0/+0.5/+1.3%p)보다 컸다. −3이 다시 오르는 탓에 7단계·5단계 순서는 여전히 맞지 않는다(`none`).
  - `backtest -study [-market KR|US|all] [-json]`은 모멘텀 옆에 둘 가격 요인 후보 비교(`stock_factor_study.go`)를 돌린다. 후보는 모두 일봉만으로, 그날까지의 봉으로만 계산한다(Qlib Alpha158과 저변동성 선별의 착상만 빌리고 코드·의존성은 쓰지 않음): 60·120일 변동성(일간 로그 수익률 표준편차), 60일 하방 변동성(하락 수익률의 제곱평균제곱근), 120일 최대 낙폭, 거래량 추세(20일 ÷ 120일 평균 거래량), 20일 가격·거래량 상관(일간 로그 수익률과 로그 거래량 변화의 상관), 1개월 수익률(단기 반전)은 낮을수록, 예전 차트 요인과 그 두 성분인 60일선·52주 고점 대비 거리는 높을수록 좋게 본다. 기준은 모멘텀 단독(두 자리 모두 모멘텀)이다. 백테스트와 같은 매수일·보유 기간에서 후보마다 단독(그날 후보 백분위)과 모멘텀 옆(후보를 백테스트 종목이 채우지 않는 수급 자리에 넣고 요인 두 개를 요구해 같은 `walkGrades`로 매김)으로 순위 IC(선행 수익률과의 순위 상관)와 상위 1/5 − 하위 1/5 수익 차(모멘텀 옆이면 +2·+3 대 −2·−3 등급), 모멘텀과의 순위 상관, 모멘텀 단독 대비 날짜별 IC·수익 차 이득을 전체·앞 절반·뒤 절반으로 낸다. t는 보유 기간이 겹치는 만큼(2개월 1, 3개월 2) 시차를 둔 Newey-West다.
  - 2026-11-23 후보 비교(차트를 빼기 전, 기준은 모멘텀+차트, 같은 222종목, 매수 104·107번, 절반은 2022-04/05에서 나눔): 앞 절반에서 고르고 뒤 절반에서 확인했다. 앞 절반에서 두 시장 모두 단독 IC와 모멘텀 옆 IC 이득이 세 기간 중 둘 이상 플러스인 후보는 거래량 추세 하나였고(모멘텀과 상관 +0.09·+0.05), 뒤 절반 국내에서 차트보다 못해(IC 이득 −0.004/−0.007/−0.031, 수익 차 이득 −1.5/−1.8/−2.5%p) 확인되지 않아 차트 대신 넣을 후보는 없었다. 변동성·하방 변동성·낙폭은 두 시장 모두 낮은 쪽이 오히려 뒤졌다(국내 단독 3개월 수익 차 변동성 −5.8~−6.8%p·낙폭 −1.9%p, 미국 단독 IC −0.03~−0.06). 가격·거래량 상관은 국내에서 두 절반 모두 단독 IC +0.02~+0.06(t 1.2~2.8)으로 가장 꾸준했지만 미국에서는 앞 절반에 신호가 없었다(−0.001/+0.013/−0.001). 1개월 반전은 국내 앞 절반에서만 강했다. 차트를 빼고 모멘텀만 쓰면 모멘텀+차트보다 국내 두 절반(앞 절반 IC 이득 +0.036/+0.039/+0.027)과 미국 뒤 절반에서 나아, 차트가 모멘텀에 더하는 정보는 거의 없었고, 이에 따라 계산 버전 3에서 차트를 뺐다.
- 재무 지표 수집(`stock_fundamentals.go`, #19)은 종목 탭 통계 줄의 시가총액·PER·PBR·배당수익률·외국인 지분율을 채운다. `KIS_APP_KEY`·`KIS_APP_SECRET`이 있을 때만 서버 시작 시 한 번, 이후 매일 서울 07:00(미국 장 마감 뒤·국내 장 시작 전이라 두 시장 모두 직전 종가, 07:00 전 수집은 전날 몫)에 돌고, 세션 계정이 추적하는데 스냅샷이 없는 종목을 요청하면 백그라운드로 한 번 더 돈다(10분 간격). 저장(`stock_fundamentals`)은 출처 값(가격·상장주식수·EPS·BPS·주당 배당금·외국인 지분율)만 하고 시가총액(가격×주식수)·PER(가격÷EPS, EPS ≤ 0이면 `deficit`)·PBR(가격÷BPS, BPS ≤ 0이면 `impaired`)·배당수익률(DPS÷가격)·ROE(EPS÷BPS)는 읽을 때 계산하므로, API(`latestFundamentals`)와 등급의 밸류·퀄리티 요인(#14, `fundamentalsSince`)이 같은 값을 쓴다. 값이 없는 항목은 `missing`에 이유(`not-configured`·`not-covered`·`not-applicable`·`no-data`·`deficit`·`impaired`·`upstream`)를 남기고, 화면은 'N/A'와 그 이유를 보여 준다. 재무 값(국내 EPS·BPS·DPS, 미국 DPS)은 7일 동안 앞 스냅샷의 것을 다시 쓰고, 다시 받다가 실패하면 이전 값을 그대로 둔다. 이전 값도 없으면 `upstream`으로 저장하고 30분 뒤 그 종목만 다시 받는다. 시세가 실패한 종목은 저장하지 않고 30분 뒤 다시 받는다. 수집이 끝날 때마다 213일(등급 183일 + 지난달 비교 30일)보다 오래된 행과 어느 계정도 추적하지 않는 종목의 행을 지운다. 로그에는 날짜·종목 수·저장·실패·지운 행 수만 남긴다. 출처(모두 조회 전용, `stock_fundamentals_kis.go`·`stock_fundamentals_dart.go`):
  - 국내 시세: 한투 주식현재가 시세(`/uapi/domestic-stock/v1/quotations/inquire-price`, `FHKST01010100`)의 현재가·상장주식수(`lstn_stcn`)·외국인 보유수량(`frgn_hldn_qty`). 외국인 지분율은 보유수량÷상장주식수다. 응답의 `hts_frgn_ehrt`는 외국인 한도 소진율이라 한도가 있는 종목(통신 등)에서는 지분율과 다르므로 쓰지 않는다.
  - 국내 재무: OpenDART(`DART_API_KEY`) 직전 회계연도 사업보고서(`reprt_code` 11011, 아직 안 나왔으면 그 전 해). 배당에 관한 사항(`alotMatter`)의 주당순이익(연결 우선)과 보통주 주당 현금배당금(`-`는 0), 주식의 총수 현황(`stockTotqySttus`) 합계 유통주식수, 전체 재무제표(`fnlttSinglAcntAll`) 연결 재무상태표의 지배기업 소유주지분(연결이 없으면 별도 재무제표의 자본총계)으로 BPS = 지배지분 ÷ 유통주식수(KRX 방식)를 낸다. DART 클라이언트(`stocksService.dart`)는 일정 수집기와 하나를 같이 쓴다: 요청은 한 번에 하나씩 100ms 간격으로 보내고, 종목→corp_code 표(`corpCode.xml`, 7일 메모리 캐시)도 한 번만 받는다. 우선주·ETF·스팩은 corp_code가 없어 `not-covered`, 키가 없으면 `not-configured`다.
  - 미국 시세: 한투 해외주식 현재가상세(`/uapi/overseas-price/v1/quotations/price-detail`, `HHDFS76200200`)의 현재가·상장주식수·EPS·BPS. 거래소는 NAS·NYS·AMS 순으로 물어 값이 오는 곳을 메모리에 기억한다(틀린 거래소는 빈 값으로 답한다). 클래스 주식은 한투 표기(`BRK.B` → `BRK/B`)로 묻는다. 펀드는 EPS·BPS를 0으로 주므로 `no-data`다. 외국인 지분율은 미국 시장에 없는 값이라 `not-applicable`이다.
  - 미국 배당: 한투 해외주식 기간별권리조회(`/uapi/overseas-price/v1/quotations/period-rights`, `CTRGT011R`, 권리유형 `03` 배당, 현지기준일로 조회)의 최근 365일 확정(`dfnt_yn` Y) USD 현금배당 합계다. 한 쪽은 100행이며 응답 헤더 `tr_cont`가 `F`·`M`이면 요청 헤더 `tr_cont: N`과 본문의 `ctx_area_nk50`·`ctx_area_fk50`으로 다음 쪽을 3쪽까지 받는다. 그보다 많으면 합계가 모자라므로 실패로 본다.
  - 토스증권 Open API에는 재무 지표 API가 없다. Alpha Vantage `OVERVIEW`는 하루 25회 한도를 종목 일정 수집기가 이미 대부분 쓰므로 쓰지 않는다.
- 수급 수집(`stock_flows.go`, #18)은 종목 탭 '수급' 카드와 등급의 수급 요인을 채운다. `KIS_APP_KEY`·`KIS_APP_SECRET`이 있을 때만 서버 시작 시 한 번, 이후 매일 서울 07:00에 돌고(07:00 전 수집은 전날 몫), 세션 계정이 추적하는데 행이 없는 국내 종목을 요청하면 백그라운드로 한 번 더 돈다(10분 간격). 대상은 주식 계정 전체의 추적 국내 종목이고, 거래일마다 한 행(`stock_flows`)에 세 출처의 열을 따로 채운다. 매 실행은 실행일 전날까지를 묻는다(당일 투자자별 매매는 장 마감 뒤 나오고, 장중에 당일을 물으면 `OPSQ2001`로 실패한다). 각 출처는 저장된 마지막 날 7일 전부터(늦게 채워지거나 고쳐지는 값을 다시 받는다), 처음 보는 종목은 223일(등급 183일 + 20거래일을 담는 40일) 전부터 받는다. 거래일 달력이 없어 주말·휴일과 빠진 날을 구분할 수 없으므로 출처마다 매 실행 한 번은 묻는다. 한 출처가 실패해도 다른 출처는 저장하고, 실패한 종목이 있으면 30분 뒤 다시 돈다. 끝날 때마다 223일보다 오래된 행과 어느 계정도 추적하지 않는 종목의 행을 지운다. 로그에는 날짜·종목 수·쓴 행·실패·지운 행 수만 남긴다. 출처(모두 한투 국내 시세 GET, KRX `J`, `stock_flows_kis.go`):
  - 종목별 투자자매매동향(일별)(`/uapi/domestic-stock/v1/quotations/investor-trade-by-stock-daily`, `FHPTJ04160001`): 입력 날짜까지 30거래일, 개인(`prsn`)·외국인(`frgn`)·기관(`orgn`) 순매수 거래대금(백만 원)과 거래대금(`acml_tr_pbmn`, 원). 30행이 차면 가장 오래된 날 전날로 다시 묻는다. 한투에 없는 코드는 날짜만 있고 가격이 빈 행으로 답해 저장하지 않는다.
  - 국내주식 공매도 일별추이(`/uapi/domestic-stock/v1/quotations/daily-short-sale`, `FHPST04830000`): 기간 안 최대 100거래일의 거래량(`acml_vol`)과 공매도 체결 수량(`ssts_cntg_qty`). 공매도 비중은 기간 합 공매도 수량 ÷ 거래량이다(한투의 `ssts_vol_rlim`과 같은 값).
  - 종목별 일별 대차거래추이(`/uapi/domestic-stock/v1/quotations/daily-loan-trans`, `HHPST074500C0`, 조회구분 3 종목): 기간 안 최대 100거래일의 대차잔고 주식수(`rmnd_stcn`)와 금액(`rmnd_amt`, 백만 원). 다른 두 출처보다 하루 늦게 나올 수 있다.
  - 미국 종목은 출처가 없다: 한투 해외주식 시세 API에는 투자자별 매매·공매도·대차 자료가 없고, 미국 시장은 투자자 유형별 일별 매매를 공개하지 않는다(기관 보유는 분기 13F뿐). FINRA 일별 공매도 거래량은 무료지만 새 연동이라 이번에 넣지 않았다. API는 `covered: false`로 답하고 카드가 그렇게 알린다. 공공데이터포털·KRX의 같은 국내 자료는 한투로 모두 받을 수 있어 쓰지 않는다(새 키 없음).
- 업비트(`crypto.go`)와 한국은행 ECOS(`economy.go`)는 공개 시세·통계 조회만 하며 파일 하나씩에 격리한다. 업비트는 키 없이 시세 API만 부르고 주문·계정 API는 부르지 않는다. 두 API는 로그인한 모든 계정에 열려 있고 `DASHBOARD_STOCKS_EMAIL`과 관계없다.
- 시장 일정(`web/src/lib/marketSchedule.ts`)은 서버 연동 없이 브라우저에서 만든다. FOMC(연준 발표)와 미국 CPI(BLS 일정표) 날짜는 표로 두고, 국내 옵션 만기(둘째 목요일, 휴장이면 앞 거래일)·미국 옵션 만기(셋째 금요일, 휴장이면 앞 거래일)·한국 수출 통계(월간 1일, 관세청 10일·20일은 11일·21일부터 다음 거래일)는 규칙과 KRX·NYSE 휴장일 표로 계산한다. 미국 발표 시각은 한국 시간으로 바꿔 보여 준다. 표는 `SCHEDULE_COVERAGE_END`(2027-12-31)까지이며 해마다 늘려야 한다.
- 종목 일정(`stock_events.go`, #16)은 주식 계정 전체의 추적 종목(관심 종목·직접 입력 보유)의 실적 발표·배당 기준일·보호예수 해제를 모으고, 응답에는 세션 계정의 추적 종목 일정만 넣는다. 출처마다 파일 하나(`stock_events_<출처>.go`)에 격리하며 모두 조회 전용이고, 한 출처가 실패하거나 키가 없어도 나머지는 표시된다. 수집기는 서버 시작 시 한 번, 매일 서울 06:30, 그리고 요청이 들어왔을 때(10분 간격, 백그라운드) 유효 기간이 지난 키만 받아 `stock_event_fetches`에 저장하므로 재시작해도 상위 호출 한도를 다시 쓰지 않는다. 실패한 키는 1시간 뒤에 다시 받는다. 로그에는 출처별 종목 수·실패 수와 상위 상태 코드만 남기고 심볼·키·URL은 남기지 않는다.
  - SEC EDGAR(키 없음): 미국 종목의 최근 1년 8-K Item 2.02(실적 공시) 접수일 + 52주를 실적 예상일로 낸다. 그 날짜 30일 안에 이미 공시가 있으면 그 분기는 끝난 것으로 보고 뺀다. 접수 시각(뉴욕 9:30 전·16:00 이후)으로 장 전·장 후를 붙인다. SEC 정책대로 `User-Agent`에 연락처(`DASHBOARD_STOCKS_EMAIL`)를 넣고 요청 간격은 200ms다. 종목→CIK 표(`company_tickers.json`)는 7일 메모리 캐시다.
  - Alpha Vantage(`ALPHAVANTAGE_API_KEY`, 무료 하루 25회): `EARNINGS_CALENDAR`(3개월, 미국 전체 1회)로 확정 실적일·장 전/후를, `DIVIDENDS`(종목마다, 7일마다)로 기준일·배당락일·주당 배당금을 받는다. 최근 24시간 20회까지만 부르고 한도 응답(`Information`·`Note`)을 받으면 그 수집을 멈춘다. 확정일이 있으면 같은 종목의 EDGAR 추정일(30일 안)은 응답에서 뺀다.
  - OpenDART(`DART_API_KEY`): 국내 종목의 최근 1년 거래소공시 중 `(잠정)실적`(정정 제외) 접수일 + 52주를 실적 예상일로 낸다. 분기마다 하나만 낸다: 그 분기(접수일 직전 분기 말)의 가장 이른 잠정실적 공시를 쓰고(삼성전자처럼 확정 실적 때 다시 내는 공시는 뺀다), 잠정실적이 없는 분기는 분기·반기·사업보고서 접수일로 대신한다. 국내 회사는 실적 발표일을 미리 공시하지 않으므로 모두 예상일이다. 종목코드→고유번호는 `corpCode.xml`(zip)을 7일 메모리 캐시하며, 클라이언트와 이 표는 재무 지표 수집기와 같이 쓴다(요청은 한 번에 하나). 기업설명회(IR) 일시는 공시 본문에만 있어 읽지 않는다. opendart.fss.or.kr은 TLS 1.2 RSA 키 교환(`TLS_RSA_WITH_AES_*_GCM_*`)만 받아 Go 기본 설정으로는 연결이 거절되므로, DART 요청에만 이 두 암호군을 더한 클라이언트를 쓴다(인증서 검증은 그대로).
  - 공공데이터포털(`DATA_GO_KR_API_KEY`, 금융위원회_주식배당정보·주식발행정보 활용신청 필요): 토스 ISIN으로 배당 기준일·주당 배당금(`getDiviInfo_V2`)을, 법인등록번호(`getItemBasiInfo_V3`)로 의무보호예수 반환일·반환 주식 수(`getLockUpRetuInfo_V3`)를 받는다. 한국예탁결제원 자료로 공공누리 제2유형(출처 표시·비상업)이며 화면에 출처를 표시한다.
  - 미국 신규 상장 보호예수는 토스 상장일 + 180일(미국 IPO 관례)로 계산한 예상일이다. 국내 보호예수는 실제 반환일(공공데이터포털)을 쓴다.
  - 웹은 홈 '다가오는 일정'(전체·내 종목·경제·수급), 일정 탭, 종목 탭의 '이 종목 일정'과 이벤트 경고 배지(14일 안 가장 가까운 일정, 예: `실적 D-6`)에 보여 준다. 키가 없는 출처는 '설정 필요'와 환경변수 이름을 표시한다.
- 내 규칙 감시(`stock_rules.go`, #17)는 계정별 규칙(손절선·종목 비중 한도·실적 발표 전 신규 매수 금지·최소 현금 비중)을 저장만 한다. 상태(정상·근접·적용 중·확인 불가)는 웹(`web/src/lib/rules.ts`)이 캐시한 직접 입력 보유·시세·종목 일정으로 계산하고(규칙은 `docs/data-model.md` 3절), 홈 '내 규칙 감시' 카드(규칙별 가장 나쁜 상태와 근접·적용 중 종목, '편집'으로 추가·수정·삭제), 보유 표 '변화·경고' 열(등급 변화 옆 근접·적용 중 칩), 종목 탭 '내 보유 · 규칙' 카드에만 보여 준다. 메일·푸시 같은 바깥 알림과 주문·계좌 API 호출은 없다. 경고 색은 종목 일정 경고와 같은 노랑이다.
- 시장 날씨(`market_weather.go`, #12)는 FRED(세인트루이스 연준, `FRED_API_KEY`) 일별 시리즈 네 개로 위험 신호를 세어 맑음(0개)·구름 조금(1개)·비(2개 이상)를 낸다. 수집기는 키가 있을 때 서버 시작 시 한 번, 이후 매일 서울 08:00(미국 장 마감과 H.15 16:15 ET 발표 뒤)에 돌고, 12시간 안에 받은 시리즈는 다시 받지 않으며(재시작·배포), 실패하면 1시간 뒤 다시 돈다. 시리즈마다 최근 400일을 `series/observations`로 받아 `market_series`에 통째로 바꿔 저장하고, API는 저장된 행만 읽는다. 시장 자료라 주식 계정이 함께 쓴다. 요청은 GET뿐이고 리디렉션을 따르지 않으며(키가 다른 호스트로 가지 않게), 로그에는 시리즈 ID·상위 상태 코드만 남기고 URL·키·응답 본문은 남기지 않는다. 신호와 기준(값은 응답 `threshold`로도 보낸다):
  - 장단기 금리차 `T10Y2Y`(10년−2년 국채): 0 미만(역전). 1970년대 이후 미국 경기 침체 앞에는 모두 역전이 있었다.
  - 하이일드 스프레드 `BAMLH0A0HYM2`(ICE BofA 미국 하이일드 OAS, %): 5 초과. 평온한 시장은 3~4%대이고 2008·2011·2016·2020·2022년 신용 경색 때 5%를 넘었다.
  - VIX `VIXCLS`(CBOE 종가): 25 초과. 장기 평균은 19~20 근처이고 25를 넘으면 공포가 높은 구간으로 본다.
  - 미국 10년물 `DGS10`: 마지막 값이 30일 이상 전 마지막 관측값보다 0.5%p 이상 오름(한 달 안의 금리 급등). 금리 수준 자체는 신호로 쓰지 않는다.
  - 네 지표가 모두 있어야 날씨를 낸다. 수집이 일부 실패하면 마지막으로 받은 값으로 계산하고 `status: 'failed'`를 함께 보낸다. 웹은 홈 '시장 날씨' 카드(금리차·하이일드·VIX, 최근 92일 추이), '미국 10년물' 지수 카드, 종목 탭 상단 띠에 보여 준다. FRED 시리즈 일부(ICE BofA, CBOE)는 원 저작권자가 있어 개인 조회 용도로만 쓴다.
- 뉴스 헤드라인(`stock_news.go`, #22)은 주식 계정 전체의 추적 종목 뉴스 제목·언론사·시각을 한투에서 받아 `stock_news`에 저장하고, 응답에는 세션 계정의 추적 종목 것만 넣는다. 한투는 기사 주소를 주지 않으므로 링크는 없다. 국내는 종합 시황/공시(제목)(`/uapi/domestic-stock/v1/quotations/news-title`, `FHKST01011800`)가 종목 근처 최신 40건을 주는데 관련 종목(`iscd1`~`iscd10`)에 그 종목이 없는 기사가 섞여 있어 그런 기사는 뺀다. 미국은 해외뉴스종합(제목)(`/uapi/overseas-price/v1/quotations/news-title`, `HHPSTH60100C1`)이 종목의 거래소를 맞혀야 최신 10건을 주므로 NAS·NYS·AMS 순으로 물어 답한 거래소를 메모리에 기억한다. 요청이 들어왔을 때 마지막 수집이 30분보다 오래된 종목만 백그라운드로 받고(5분 간격), 수집마다 14일보다 오래된 기사와 아무도 추적하지 않는 종목의 기사를 지운다. 웹은 홈 '내 종목 뉴스'(추적 종목 전체 최신 30건)와 종목 탭 '뉴스'(그 종목 최신 20건)에 보여 준다. 시세처럼 한투 약관 제5조③(제3자 제공 금지)의 적용을 받으며, 가족 계정에 보여 주는 것은 소유자 결정이다.
- 보조 심리 지표(`market_sentiment.go`, #24)는 등급에 쓰지 않는 참고 지표다. 수집기는 주식 기능이 켜져 있으면 서버 시작 시 한 번, 이후 매일 서울 16:30(국내 파생상품 장 마감 뒤)에 돌고, 실패한 출처가 있으면 1시간 뒤 다시 돈다. 출처마다 따로 실패하며 키가 없거나(`unconfigured`) 공공데이터포털 활용신청이 아직 승인되지 않으면(`SERVICE_KEY_IS_NOT_REGISTERED_ERROR` → `unregistered`, 화면은 '신청 대기') 그 출처만 비고 나머지는 그대로다. 값은 `market_sentiment`에 날짜별로 저장하고 450일보다 오래된 행은 지운다. API는 저장된 행만 읽는다.
  - 코스피200 풋/콜 비율: 금융위원회_파생상품시세정보(`getOptionsPriceInfo_V2`, `DATA_GO_KR_API_KEY`, 15094802 활용신청)의 종목별 거래량(`trqu`)·미결제약정(`opnint`)을 정규 월물(`prdCtg` `파생 옵션 코스피200`, 위클리·미니 제외)만 콜·풋으로 합친다. 영업일 다음 날 13시 이후에 나오므로 최근 7일 중 합계가 없는 영업일만 다시 묻는다. 한투 옵션전광판(`display-board-callput`)은 월물마다 가장 높은 행사가 100개만 답해(2026-11-23: 코스피200 730.83인데 1347.5~1595) 합계(콜 167·풋 5계약)가 시장 전체가 아니므로 쓰지 않는다. 비교값: 한투 시장별 투자자매매동향(`FHPTJ04030000`, `K2I`·`OC01`/`OP01`)의 투자자별 매수 합계는 11-23 콜 66,055·풋 65,084계약(매도 합계와 같음)이고, 공식 합계는 11-20 콜 75,471·풋 55,732계약이다.
  - VKOSPI: 금융위원회_지수시세정보(`getDerivationProductMarketIndex_V2`, 지수명 `코스피 200 변동성지수`, 15094807 활용신청), 하루 늦다.
  - 코스피200 ATM 내재변동성: 한투, 그날 15:50 이후에만 받는다. 코스피200 지수(`FHPUP02100000`)를 5포인트 단위로 반올림한 행사가에서 7일 넘게 남은 가장 가까운 월물(`FHPIO056104C0`)의 콜·풋 시세(`FHMIF10000000`) 내재변동성 평균이다. 종목코드 앞 여섯 글자는 전광판에서 얻고, 행사가 부분은 1000 미만이면 정수(`730`), 이상이면 2.5포인트 단위 일련번호(`A01`=1000, `C41`=1595)다. 응답의 행사가·권리가 다르면 실패로 본다. 휴장일에는 한투가 직전 장 값을 주므로 직전 저장값과 같으면 저장하지 않는다.
  - 미국: FRED의 Cboe 변동성 지수 `VXNCLS`(나스닥100)와 종목 VIX `VXAPLCLS`·`VXAZNCLS`·`VXGOGCLS`(GOOGL·GOOG)·`VXGSCLS`·`VXIBMCLS`. 종목 VIX는 세션 계정이 추적하는 종목만 응답한다. 미국 풋/콜 비율은 무료로 쓸 수 있는 출처가 없다(Cboe 자동 수집 금지, Alpha Vantage 유료).
  - 반도체: 한국은행 ECOS 생산자물가지수(품목별) `404Y016`의 DRAM(`30911201AA`)·플래시메모리(`30911202AA`), 월간(2020=100). 현물가(DRAMeXchange)는 유료·재배포 금지라 쓰지 않는다.
  - 출처 표시: 카드 아래에 금융위원회(한국거래소, 공공누리 제4유형)·한국투자증권·Cboe/FRED·한국은행 ECOS와 FRED 문구 "This product uses the FRED® API but is not endorsed or certified by the Federal Reserve Bank of St. Louis."를 넣는다. 공공누리 제4유형은 출처 표시·비상업·변경 금지이고 제3자 제공을 금지하며, 풋/콜 비율은 원자료를 합산한 값이다. 가족 계정 공유는 소유자 결정이다. 네이버 데이터랩은 새 키(NAVER API HUB)가 필요해 넣지 않았다.
- 공모전 목록(`hackathons.go`, 처음 해커톤만 다룰 때의 이름 유지)은 출처마다 파일 하나(`hackathons_<출처>.go`)에 격리하며 모두 로그인·키 없는 조회 전용이다. Dev-Event는 `brave-people/Dev-Event` `README.md` 원문의 월별 섹션 `대회` 항목, Devpost는 공개 목록 JSON(온라인·모집 중/예정), Devfolio는 공개 검색 API(POST, 신청 중·예정), Unstop은 공개 검색 API(모집 중, 최대 5쪽 300건), MLH는 시즌 페이지(`/seasons/<연도>/events`)에 들어 있는 JSON을 읽으며 이 다섯 출처의 항목은 분야가 `hackathon`이다. 콘테스트코리아는 전 분야 공모전 목록 HTML(접수중·예정, 마감 순 500개로 접수중 전체), 링커리어는 공개 GraphQL(모집 중 공모전 4쪽 400건으로 전체와 `해커톤`·`hackathon` 검색, 500개, 참가 대상·게시 시각 포함)을 읽는다. 씽굿은 목록 JSON(POST, 접수중, 쪽 크기가 10으로 고정이고 초당 5쪽쯤만 답해 전체 약 290건은 제한 시간에 못 받으므로 마감이 가까운 1~5쪽과 최신 공고 1~10쪽을 한 번에 동시에), 올콘은 목록 JSON(POST form, 마감 순, 1쪽을 받은 뒤 최대 12쪽까지 동시에, 광고 행이 쪽마다 반복되어 ID로 중복 제거), 위비티는 목록 HTML(접수중 1~8쪽 약 120건)을 읽는다. 위비티 목록에는 날짜가 없어 마감일을 서울 기준 오늘 + `D-N`일(날짜만)로 계산하고 시작일은 비운다. 새 세 출처의 링크는 받아 온 주소와 무관하게 공개 사이트 주소로 만들며, 첫 쪽 실패·구조 변경만 출처 실패이고 뒤쪽 실패는 건너뛴다. 출처의 분야 이름을 `ContestField`로, 대상 이름(`누구나`·`제한없음` → 셋 다, `대학` → 대학생, `일반`·`직장` → 일반인, 초·중·고·청소년 → 청소년)을 `ContestTarget`으로 옮기며, 제목에 해커톤이 들어가면 `hackathon`을 더한다. 한 출처가 실패하거나 형식이 바뀌어도 다른 출처는 표시되며, 실패한 출처는 서버 메모리의 이전 목록을 유지한다. 서버도 이전 목록이 없으면 브라우저가 그 출처의 아직 끝나지 않은 이전 항목을 유지한다.
- 공모전 출처 요청(`hackathonClient`)은 인증서 체인을 마저 채워 검증한다(`hackathons_tls.go`). 올콘처럼 서버가 중간 인증서를 보내지 않으면 브라우저처럼 인증서의 CA Issuers 주소에서 발급자 인증서를 한 번 내려받아 메모리에 두고, 시스템 루트와 접속한 호스트 이름으로 다시 검증한다. 내려받은 인증서는 중간 인증서로만 쓰므로 신뢰하지 않는 체인을 통과시키지 않는다.
- 같은 공모전 합치기(`hackathons_dedupe.go`): 먼저 제목에 적힌 마감 시각(`(~11. 23.(월) 17:00)`)이 출처 마감과 같은 날이고 더 이르면 그 시각을 마감으로 쓴다. 끝난 항목은 빼되 오늘 끝난 항목은 합치기에 넣어, 17:00에 마감한 출처가 날짜만 주는 출처의 같은 공모전도 닫게 한다. 키는 제목을 소문자로 바꾸고 앞머리 `[주최]`·`【…】`와 괄호 메모(`(~11/26)`·`(내용수정)`)를 지운 뒤(지우면 키가 너무 짧아질 때는 남김) 연도(`20NN년`)·회차(`제 N 회`)를 지우고 글자·숫자만 남긴 것이다(6글자 이상). 마지막 날(서울)이 하루 이내로 차이 나는 항목 중 ① 키가 같거나(같은 출처의 중복 게시 포함) ② 출처가 다르고 한 키가 다른 키를 포함하며 짧은 쪽이 12글자 이상이거나 ③ 출처가 다르고 주최가 같으며(법인 표기 `(주)` 등 무시, 한쪽이 다른 쪽을 포함해도 같음) 키의 두 글자 묶음 유사도(Dice)가 0.7 이상이고 서로 다른 종류(`사진`과 `영상` 등)를 말하지 않으면 하나로 묶는다. 주최가 다른 비슷한 이름(`경상일보 신춘문예`·`경인일보 신춘문예`)은 묶지 않는다. 대표는 출처 우선순위(`devevent, devpost, devfolio, unstop, mlh, linkareer, thinkgood, contestkorea, allcon, wevity`)가 가장 높은 항목이고 나머지는 `others`에 들어간다. 분야·대상은 합집합, 주최·상금·장소·무료 여부는 대표 값이 비었을 때만 채우고, 마감은 대표와 같은 날인 항목 중 가장 이른 시각, `addedAt`은 묶음에 `0`이 있으면 `0`, 아니면 가장 이른 값이다.
- 처음 본 시각·마감 변경(`hackathons_seen.go`): 출처를 실제로 새로 받아 왔을 때만 SQLite `contest_seen`에 기록하고(그 출처의 첫 추적이면 `first_seen = 0`), 응답의 `addedAt`·`previousEnd`(최근 14일 안에 바뀐 마감의 이전 값)를 채운다. `addedAt`은 처음 본 시각이지만, 출처가 준 게시 시각(링커리어 `createdAt`, 씽굿 `putup_sdt`)이나 없으면 접수 시작이 그보다 7일 넘게 이르면 그 시각을 쓴다(오래된 공고가 늦게 목록에 들어와도 새 공고가 되지 않게). DB 오류는 로그만 남기고 `0`·`null`로 응답을 계속한다. 상위 요청 중에는 트랜잭션을 열지 않는다.
- 메일은 공급자마다 파일 하나(`mail_gmail.go`, `mail_microsoft.go`, `mail_imap.go`)에 격리하고 공통 응답 모양(`MailBox`, `MailBody`)과 미리보기·문자셋 정리(`mailPreview`, `charsetText`)만 `mail.go`에 둔다. 모두 받은편지함 조회 전용이며 목록 응답에는 본문 대신 앞부분 한 줄 미리보기(평문, 공백 정리, 200자)만 넣고, 메일 화면에서 연 메시지 하나만 본문 전체(`MailBody`: 첫 `text/html`, 없으면 첫 `text/plain` 부분, 4MiB까지)를 받는다. 첨부는 받지 않는다. Gmail은 로그인과 별개인 메일 전용 Google 연결(`gmail_tokens`, 계정당 5개까지, 로그인 Google 계정이 아니어도 됨)로 `INBOX` 라벨의 안 읽은 수와 최근 20개 메시지의 `format=metadata`(From·Subject와 Gmail `snippet`)를 읽고, 연 메시지는 `format=full`(첨부는 `attachmentId`로만 오고 받지 않음)로 읽는다. Microsoft는 Graph `me/mailFolders/inbox`의 `unreadItemCount`와 최근 20개(`id,subject,from,receivedDateTime,isRead,webLink,bodyPreview`)를 읽고, 연 메시지는 `me/messages/{id}?$select=body`로 읽는다. IMAP은 `EXAMINE INBOX`(읽기 전용)로 열어 `UNSEEN` 수와 마지막 20개의 `ENVELOPE`·`FLAGS`·`UID`·`BODYSTRUCTURE`를 받고, 첫 `text/plain`(없으면 `text/html`) 부분의 앞 4KiB만 `BODY.PEEK[<부분>]<0.4096>`으로 받는다. 연 메시지는 다시 로그인해 `EXAMINE` 후 그 UID의 `BODYSTRUCTURE`와 첫 `text/html`(없으면 `text/plain`) 부분을 `BODY.PEEK[<부분>]<0.6291456>`으로 받는다. 어느 쪽도 `\Seen`이 바뀌지 않는다. 전송 인코딩(base64·quoted-printable)과 문자셋을 풀고, 미리보기는 HTML을 태그·`script`·`style`을 버린 텍스트로 바꾼 뒤 줄인다. 한 공급자의 실패는 다른 공급자 요청에 영향을 주지 않는다.
- 연 메일의 HTML 본문(`web/src/lib/mailHtml.ts`, `MailPage.tsx`의 `MailHtmlFrame`)은 `DOMParser`로 파싱해 `script`·`iframe`·`object`·`embed`·`link`·`meta`·`base`·SVG `animate`·`set` 등과 `on*`·`ping`·`srcset`·`poster` 속성을 지우고, 링크(`a`·`area`)는 `http:`·`https:`·`mailto:` 주소만 남겨 `target=_blank`·`rel="noopener noreferrer"`로 바꾼다(새 탭은 sandbox를 벗어나므로 `javascript:` 링크가 남으면 안 된다). `img src`는 `cid:`면 `MailBody.images`의 `data:` 이미지로, 래스터 `data:image/…`는 그대로, `http(s)`는 `/api/mail/image?url=`로 바꾸고 그 밖은 지운다. 틀은 `sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"`(스크립트·양식·상위 이동 없음)이고 `srcdoc`에는 CSP `default-src 'none'; img-src data: <출처>/api/mail/image; font-src data:; style-src 'unsafe-inline'`(이미지는 서버를 거쳐서만, 글꼴·외부 스타일 같은 추적 차단)와 referrer 끄기만 있는 빈 문서를 넣는다. 틀이 열리면 검사한 노드를 문자열로 되돌리지 않고 `importNode`로 그대로 옮기므로, 다시 파싱하면서 지운 요소가 되살아나는(mXSS) 일이 없다. 기본 보기는 `bgcolor`·`background` 속성과 인라인·스타일시트의 `background`·`background-color`·`background-image`를 지워 메일이 읽기 창 바탕에 놓이게 하고, 계산된 글자색의 상대 휘도가 0.25 미만이면 색상은 두고 밝게 바꾼다(이미지는 그대로). '원래 배경으로 보기'는 배경을 지우지 않고 흰 바탕 틀로 다시 연다. `allow-same-origin`은 페이지가 틀을 채우고 높이를 재기 위한 것이며 틀 안에서는 스크립트가 돌지 않는다. 틀은 내용 높이만큼 커지고 읽기 창이 스크롤한다.
- 메일 원격 이미지(`mail_image.go`, `GET /api/mail/image`): 서버가 대신 받아 보내므로 보낸 사람에게 브라우저의 쿠키·referrer·주소가 가지 않는다(열람 사실은 ser8 주소로 드러날 수 있다). `http`·`https`의 80·443 포트만, 사용자 정보 없는 URL만 받는다. 해석한 주소가 하나라도 공인 주소가 아니면 거절하고(IMAP과 같은 `publicMailAddr`), 검사한 IP로 직접 접속하며, 리디렉트는 3번까지 매번 같은 검사를 하고 `Referer`를 지운다. 응답은 200과 래스터 이미지 형식(`image/png`·`jpeg`·`gif`·`webp`·`avif`·`bmp`, SVG 제외)만 10MiB까지 넘기고, `Content-Security-Policy: default-src 'none'; sandbox`와 `nosniff`를 붙인다. URL은 로그에 남기지 않는다.
- IMAP 접속 대상(`mail_imap.go`): 포트는 993(암시적 TLS, 인증서·호스트 이름 검증)만 쓴다. 호스트는 IP 리터럴이 아닌 소문자 도메인 이름만 받고, 해석한 주소가 하나라도 공인 주소가 아니면(loopback·사설·링크 로컬·CGNAT `100.64.0.0/10`·ULA·멀티캐스트·미지정) 400으로 거절한다. 검사한 IP로 직접 접속해 DNS 재바인딩을 막는다. 연결·로그인·조회 전체는 20초 안에 끝나야 한다. 비밀번호는 요청 처리 중 메모리에만 있고, 호스트·사용자 이름·비밀번호·IMAP 응답 원문은 로그에 남기지 않는다.

### 서버 경계

`cmd/server`는 단일 `package main`과 **리소스 1개 = 파일 1개**를 유지한다. `main.go`는 라우트·설정·DB 초기화, 각 리소스 파일은 해당 핸들러와 저장을 맡는다.

DB를 사용하는 핸들러는 `*server`의 메서드로 만들고 DB·설정을 주입한다. 흐름은 핸들러의 입력 해석 → 리소스별 처리 → SQL 또는 외부 API다. 단순 CRUD를 위한 별도 서비스·저장소 인터페이스 계층은 만들지 않는다. 공유 로직이 실제로 필요해질 때만 분리한다.

DB·상위 API가 꺼져도 다른 리소스의 요청을 불필요하게 묶어 실패시키지 않는다. 핸들러 검증은 `httptest`로 하며 ser8 전용 서버를 `go run`으로 실행하지 않는다.

## 4. API: 현재 구현과 설계의 구분

### 구현된 서버 API

Todo, 링크, 메모와 시간표는 SQLite를 사용하며 모든 조회·수정은 세션의 계정으로 한정한다. 이 리소스와 캘린더·`/api/auth/me`는 유효한 세션이 없으면 401 `login required`를 반환한다. 다른 계정의 Todo·메모 ID는 404로 처리한다. 대시보드 배치 API는 없다(배치는 계정별·기기별 브라우저 저장소). 식단·제거된 `/api/layout`은 로그인 없이 기존 동작을 유지한다.

`/api/stocks/*`는 세션이 없으면 401이며, 세션이 있어도 `DASHBOARD_STOCKS_EMAIL`(소유자)·`DASHBOARD_STOCKS_MEMBERS` 계정이 아니거나 `DASHBOARD_STOCKS_EMAIL`이 비어 있으면 403 `stocks not enabled`다. 관심 종목·직접 입력 계좌는 세션 계정 것만 읽고 바꾼다. 토스가 설정되지 않았을 때 시세·차트·검색은 503 `stock quotes not configured`를 반환한다.

| 메서드 | 경로 | 요청 | 응답 |
|---|---|---|---|
| GET | `/api/auth/login` | 없음 | state·PKCE 쿠키 설정 후 Google 동의 화면으로 303 이동 |
| GET | `/api/auth/callback` | `code`, `state` 또는 `error` | OAuth 쿠키 삭제, 성공 시 세션 쿠키 설정. `/?login=ok#/dashboard`·`/?login=denied#/dashboard`·`/?login=failed#/dashboard`로 303 이동 |
| GET | `/api/auth/me` | 세션 쿠키 | 200 `Account { id, email }`, 세션 없음·만료 시 401 |
| POST | `/api/auth/logout` | 세션 쿠키(선택) | 세션 삭제·쿠키 만료 후 204. 세션이 없어도 204 |
| POST | `/api/auth/logout-all` | 세션 쿠키 | 이 계정의 모든 세션 삭제·쿠키 만료 후 204, 세션 없음 401 |
| GET | `/api/todos` | 없음 | 200 `Todo[]` |
| POST | `/api/todos` | `{title, done?}` (`id`는 서버가 발급) | 201 `Todo` |
| PATCH | `/api/todos/{id}` | `{title?, done?}` | 200 `Todo` |
| DELETE | `/api/todos/{id}` | 없음 | 204 |
| GET | `/api/links` | 없음 | 200 `Link[]` |
| PUT | `/api/links` | `Link[]` | 204, 배열 순서대로 전체 교체 |
| GET | `/api/memo/sections` | 없음 | 200 `MemoSection[]`, `position` 순 |
| POST | `/api/memo/sections` | `{name}` | 201 `MemoSection`, 빈 본문으로 맨 뒤에 추가 |
| PATCH | `/api/memo/sections/{id}` | `{name?, body?, position?}` | 200 `MemoSection`, 순서 변경도 원자적으로 반영 |
| DELETE | `/api/memo/sections/{id}` | 없음 | 204 |
| GET | `/api/timetable` | 없음 | 200 `string[]`, 저장된 수업이 있는 학기 목록을 최신 학기부터 반환. 내용은 변경하지 않음 |
| GET | `/api/timetable/{semester}` | 없음 | 200 `TimetableEntry[]`(`subjectCode`·`section` 포함), 미저장 학기도 빈 배열 |
| PUT | `/api/timetable/{semester}` | `TimetableEntry[]` | 204, 해당 학기만 전체 교체. `subjectCode`는 6자리·`section`은 5자리 숫자 또는 빈 문자열이며 형식이 틀리면 400, 생략하면 `''` |
| GET | `/api/timetable-settings` | 세션 쿠키 | 200 `TimetableSettings { semester: string \| null, eclassCourses: {학기: {과목명: ID}} }`, 미저장 시 `{"semester":null,"eclassCourses":{}}` |
| PUT | `/api/timetable-settings` | `TimetableSettings`, 본문 최대 64KiB | 204, 계정의 표시 학기·eclass 과목 연결 전체 교체. JSON·학기 형식 오류, 누락·null인 `eclassCourses`, 빈 과목명, `A`+숫자가 아닌 ID는 400 |
| GET | `/api/calendar/events?days=14` | `days` 1~60(기본 14), 세션 쿠키 | 200 `CalendarEvent[]`, 해당 계정의 `primary` 캘린더를 서울 날짜별 종일 일정 우선·시간 일정은 실제 시작 시각 순으로 반환. 반복 일정은 인스턴스로 펼침. 캘린더 미연결·권한 만료 403, 상위 실패 502, `days` 오류 400 |
| POST | `/api/calendar/events` | `CalendarEventInput { title, start, end, allDay, location }`, `Content-Type: application/json`(아니면 415), 본문 최대 64KiB, 세션 쿠키 | 201 `CalendarEvent`. 제목 공백·500자 초과, 장소 1000자 초과, `allDay`와 맞지 않는 형식(종일 `YYYY-MM-DD`, 아니면 RFC 3339), `end`가 `start` 이후가 아니면 400. 제목이 `(제목 없음)`이면 Google에 제목을 보내지 않아 제목 없는 일정으로 남는다. 미연결이거나 저장된 권한에 쓰기 범위가 없으면 403, 상위 실패 502 |
| PATCH | `/api/calendar/events/{id}` | `CalendarEventInput` | 200 `CalendarEvent`. 제목·장소·시간만 바꾸고 설명·참석자 등은 유지. `id`는 `[A-Za-z0-9_]` 1~1000자(아니면 400). 없거나 삭제된 일정 404, 그 밖은 POST와 같음 |
| DELETE | `/api/calendar/events/{id}` | 없음 | 204. 오류는 PATCH와 같음 |
| GET | `/api/stocks/watchlist` | 없음 | 200 `string[]` 순서대로 |
| PUT | `/api/stocks/watchlist` | `string[]` 최대 50개, 중복 없음, 심볼 형식, 본문 16KiB | 204 전체 교체, 아니면 400 |
| GET | `/api/stocks/search?q=` | `q` 1~40자 | 200 `StockSearchResult[]` 최대 20개. 토스 미설정 503, 상위 실패 502 |
| GET | `/api/stocks/quotes?symbols=A,B` | 1~100개 | 200 `StockQuote[]` 요청 순서대로이며 토스에 없거나 상장 중이 아닌 종목은 뺀다. 형식 오류 400, 미설정 503, 상위 실패 502 |
| GET | `/api/stocks/candles?symbol=&interval=day\|week\|month` | | 200 `StockCandle[]` 오래된 것부터(일봉 약 1년, 주봉 약 3년, 월봉 약 10년). 없는 종목 404, 미설정 503, 상위 실패 502 |
| GET | `/api/stocks/indices` | 없음 | 200 `MarketIndex[]` 항상 5개(KOSPI, KOSDAQ, SPX, COMP, DJI). 항목마다 `error`와 수집한 일봉의 최근 92일 종가 `history`(국내는 토스, 미국은 한투 일봉) |
| GET | `/api/stocks/portfolio` | 없음 | 200 `Portfolio`. 세션 계정의 직접 입력 계좌만, 토스 시세로 평가 |
| GET | `/api/stocks/trades` | 없음 | 200 `StockTradeList`. 세션 계정의 직접 입력 매매 전체 |
| GET | `/api/stocks/events` | 없음 | 200 `StockEventList`. 세션 계정 추적 종목의 각 시장 오늘부터 400일 안 일정과 출처 상태. 저장된 수집 결과만 읽고, 필요하면 수집을 백그라운드로 시작한다 |
| GET | `/api/stocks/consensus?symbol=` | 심볼 형식 | 200 `StockConsensus`. 저장된 스냅샷만 읽고 증권사를 부르지 않는다. 제공자가 없으면 `configured: false`, 제공자가 이 종목의 시장을 다루지 않으면 `covered: false`, 자료가 없거나 세션 계정이 추적하지 않는 종목이면 `latest: null`. 형식 오류 400 |
| GET | `/api/stocks/grades` | 없음 | 200 `StockGradeList`. 세션 계정 추적 종목의 최신 등급(등급·점수 순)과 30일 전 등급. 저장된 행만 읽는다 |
| GET | `/api/stocks/grades/history?symbol=` | 심볼 형식 | 200 `StockGradeHistory`. 최근 183일 등급, 오래된 것부터. 세션 계정이 추적하지 않는 종목은 빈 `points`, 형식 오류 400 |
| GET | `/api/stocks/grades/symbol?symbol=` | 심볼 형식 | 200 `StockGradeOne`. 추적 종목은 저장된 최신 등급, 그 밖은 요청 때 계산한 `preview` 등급(30분 재사용). 등급을 낼 수 없으면 `grade: null`. Toss 키 없음 503, 일봉 조회 실패 502·없는 종목 404, 형식 오류 400 |
| GET | `/api/stocks/fundamentals?symbol=` | 심볼 형식 | 200 `StockFundamentals`. 저장된 스냅샷만 읽고 출처를 부르지 않는다. 한투 키가 없으면 `configured: false`, 세션 계정이 추적하지 않으면 `tracked: false`와 `latest: null`, 추적하는데 아직 스냅샷이 없으면 `latest: null`이며 백그라운드 수집을 시작한다. 형식 오류 400 |
| GET | `/api/stocks/flows?symbol=` | 심볼 형식 | 200 `StockFlows`. 저장된 행만 읽고 출처를 부르지 않는다. 최근 80일 행으로 5·20거래일 합(투자자별 순매수·공매도 비중)과 최신 대차잔고·5·20거래일 변화를 낸다. 한투 키가 없으면 `configured: false`, 미국 종목은 `covered: false`, 세션 계정이 추적하지 않으면 `tracked: false`이고, 미국 종목이거나 추적하지 않으면 창과 `lending`이 비어 있다. 추적하는 국내 종목에 아직 행이 없으면 백그라운드 수집을 시작한다. 형식 오류 400 |
| GET | `/api/stocks/grades/backtest` | 없음 | 200 `GradeBacktest`. 세션 계정 추적 종목의 저장된 일봉으로 요청마다 계산한 워크포워드 등급 백테스트(모멘텀만). 일봉이 모자라면 `rebalances: 0`, `recommended: 'insufficient'` |
| GET | `/api/stocks/market-weather` | 없음 | 200 `MarketWeather { status, weather, risks, updatedAt, signals }`. `signals`는 항상 4개(`curve`·`highYield`·`vix`·`us10y` 순)이며 항목마다 마지막 값·날짜·30일 변화·기준값·위험 여부와 최근 92일 `history`. 저장된 수집 결과만 읽고 FRED를 부르지 않는다. 키가 없으면 `status: 'unconfigured'`, 아직 수집 전이면 `'pending'`(값은 `null`) |
| GET | `/api/stocks/sentiment` | 없음 | 200 `MarketSentiment { sources, indicators }`. `sources`는 다섯 출처(`datagokr-options`·`datagokr-index`·`kis`·`fred`·`ecos`)의 상태, `indicators`는 고정 7개(`putCallVolume`·`putCallOpenInterest`·`vkospi`·`atmIv`·`vxn`·`dram`·`flash`) 뒤에 세션 계정이 추적하는 미국 종목 중 Cboe 종목 VIX가 있는 것의 `stockIv`. 항목마다 저장된 점(일별 92일, 월별 450일). 저장된 행만 읽는다 |
| GET | `/api/stocks/news?symbol=` | `symbol` 생략 가능, 있으면 심볼 형식 | 200 `StockNewsList`. 저장된 한투 뉴스 제목만 읽는다. `symbol`이 없으면 세션 계정 추적 종목 전체의 최신 30건, 있으면 그 종목 최신 20건(추적하지 않으면 `tracked: false`와 빈 목록). 30분보다 오래된 종목이 있으면 백그라운드 수집을 시작한다. 한투 키가 없으면 `configured: false`. 형식 오류 400 |
| GET | `/api/stocks/accounts` | 없음 | 200 `ManualAccount[]` id 순 |
| POST | `/api/stocks/accounts` | `{name}` 1~40자 | 201 `ManualAccount`. 계정당 20개 초과·형식 오류 400 |
| PATCH | `/api/stocks/accounts/{id}` | `{name}` | 200 `ManualAccount`, 없음 404 |
| DELETE | `/api/stocks/accounts/{id}` | 없음 | 204, 그 계좌의 매매도 삭제. 없음 404 |
| POST | `/api/stocks/manual-trades` | `ManualTradeInput`, 본문 16KiB | 201 `ManualTrade`. 형식 오류 400, 계좌 없음 404, 그 시점 보유보다 많은 매도 409 |
| PATCH | `/api/stocks/manual-trades/{id}` | `ManualTradeInput` 전체 | 200 `ManualTrade`. 오류는 POST와 같다 |
| DELETE | `/api/stocks/manual-trades/{id}` | 없음 | 204. 남은 매도가 보유를 넘게 되면 409, 없음 404 |
| GET | `/api/stocks/rules` | 없음 | 200 `StockRule[]` id 순 |
| POST | `/api/stocks/rules` | `StockRuleInput`, 본문 16KiB | 201 `StockRule`. 형식 오류·계정당 50개 초과 400, 같은 종류·대상의 규칙이 있으면 409 |
| PATCH | `/api/stocks/rules/{id}` | `StockRuleInput` 전체 | 200 `StockRule`. 없음 404, 다른 규칙과 종류·대상이 겹치면 409, 형식 오류 400 |
| DELETE | `/api/stocks/rules/{id}` | 없음 | 204, 없음 404 |
| GET | `/api/crypto/tickers?markets=KRW-BTC,KRW-ETH` | 1~20개, `^(KRW\|BTC\|USDT)-[A-Z0-9]{1,15}$`, 중복 없음 | 200 `CryptoTicker[]` 요청 순서대로. 서버가 목록별로 3초(실패 10초) 캐시한다. 형식 오류 400, 업비트에 없는 마켓이 하나라도 있으면 404, 상위 실패 502 |
| GET | `/api/economy/indicators` | 없음 | 200 `EconomyIndicator[]` ECOS 100대 통계지표 순서대로. 서버가 1시간(실패 2분) 캐시한다. `ECOS_API_KEY` 미설정 503, 상위 실패(잘못된 키·한도 초과 포함) 502 |
| GET | `/api/search/suggest?q=` | `q` 0~200자(앞뒤 공백 제거) | 200 `string[]` Google 자동완성 추천 검색어 최대 8개, 빈 `q`는 Google에 묻지 않고 `[]`. 캐시하지 않고(`Cache-Control: no-store`) 검색어를 저장·기록하지 않는다. 200자 초과 400, 세션 없음 401, 상위 실패 502 |
| GET | `/api/hackathons` | 세션 쿠키 | 200 `HackathonList`, 모든 출처 항목을 합쳐 같은 공모전은 한 항목으로 묶고 `end`가 이른 순(끝난 항목 제외). 출처별로 1시간(실패 5분) 캐시하며 출처마다 8초 안에 받지 못하면 실패로 본다. 실패한 출처는 이전 목록을 쓰고 `failed`에 넣는다. 모든 출처가 실패했고 이전 목록도 없으면 502, 세션 없음 401 |
| GET | `/api/contest-marks` | 세션 쿠키 | 200 `ContestMark[]`(`title`·`url`·`end` 포함), `updatedAt` 내림차순. 세션 없음 401 |
| PUT | `/api/contest-marks` | `{ "id": string, "status": "interested" \| "applied" \| "hidden" \| null, "title"?: string, "url"?: string, "end"?: string \| null }`, 본문 8KiB | 204. `status`가 `null`이거나 없으면 삭제이며 없는 표시를 지워도 204. `title`·`url`·`end`는 표시할 때의 공모전이며 비었거나 없으면 전에 저장한 값을 그대로 둔다. JSON 아님·뒤에 남는 데이터, 본문 8KiB 초과, `id`가 `^[a-z]{2,20}:.+$`에 안 맞거나 600바이트 초과, 알 수 없는 `status`, `title` 500자 초과, `url`이 https가 아니거나 1000바이트 초과, `end`가 날짜(`YYYY-MM-DD`)·RFC 3339가 아님, 계정당 2000개 초과(`too many marks`)는 400. 저장할 때 1년 지난 이 계정의 표시를 지운다. 세션 없음 401 |
| GET | `/api/meals?dorm=kb` | `dorm`은 `kb`·`sunglim`·`surim`(기본 `kb`) | 200 `DormMenu`, 생활관 사이트(`/livng/dining/?foodtype=`)의 이번 주 식단. 서버가 학사별로 30분 캐시한다. `dorm` 오류 400, 상위 실패·구조 변경(식단 행 없음) 502 |
| GET | `/api/mail/gmail` | 세션 쿠키 | 200 `GmailAccount[] { id, email }`, 이 계정이 연결한 Gmail(연결 순). `id`는 Google 계정 id(`sub`, 숫자) |
| GET | `/api/mail/gmail/connect` | 세션 쿠키 | state·PKCE를 `__Host-dashboard_gmail_oauth`(10분)에 두고 Google 동의 화면(`openid email https://www.googleapis.com/auth/gmail.readonly`, `access_type=offline`, `prompt=select_account consent`)으로 303. redirect URI는 `GOOGLE_REDIRECT_URL`과 같은 출처의 `/api/mail/gmail/callback` |
| GET | `/api/mail/gmail/callback` | `code`, `state` 또는 `error`, 세션 쿠키 | OAuth 쿠키 삭제. 확인된 이메일·`gmail.readonly` 허용·refresh token이 있으면 `(계정, sub)`로 UPSERT(같은 Gmail 재연결은 토큰 교체)하고 `/?mail=ok&provider=gmail#/mail`. 거부 `mail=denied`, 그 밖의 실패·세션 없음·6번째 Gmail은 `mail=failed`(모두 `&provider=gmail`). 로그인 세션·`google_tokens`는 바꾸지 않는다. 미리보기 전에 `gmail.metadata`로 연결한 토큰은 계속 쓰며 그 Gmail의 `preview`는 `''`다 |
| GET | `/api/mail/gmail/{id}/inbox` | 세션 쿠키 | 200 `MailBox`(최근 20개, 새것부터). 메시지 `url`은 `https://mail.google.com/mail/?authuser=<그 Gmail 주소>#all/<id>`. `id`가 `^[0-9]{1,64}$`가 아니면 400, 연결되지 않은 id 404, `invalid_grant`·복호화 실패(행 삭제)·범위 없음 403 `mail not connected`, 상위 실패 502 |
| GET | `/api/mail/gmail/{id}/messages/{messageId}` | 세션 쿠키 | 200 `MailBody`(`format=full`, HTML이 가리키는 인라인 이미지는 첨부 API로). `id` 형식 오류나 `messageId`가 `^[A-Za-z0-9]{1,64}$`가 아니면 400, 연결되지 않은 id 404, `invalid_grant`·복호화 실패 403 `mail not connected`, 본문을 읽을 수 없는 동의(예전 `gmail.metadata`는 Gmail이 `forbidden`으로 거절)·범위 없음 403 `mail body needs reconnect`(웹은 'Gmail 다시 연결' 버튼을 보인다). 속도 제한 403·그 밖의 상위 실패(없는 메시지 포함) 502. 403의 Google `reason` 코드만 로그에 남긴다 |
| DELETE | `/api/mail/gmail/{id}` | 세션 쿠키 | 204, 그 Gmail 토큰 삭제. 없어도 204, 형식 오류 400 |
| GET | `/api/mail/microsoft` | 세션 쿠키 | 200 `MailBox`, `url`은 Graph `webLink`(https가 아니면 `''`). Microsoft 설정 없음 503 `microsoft mail not configured`, 미연결·`invalid_grant` 403 `mail not connected`(폐기된 토큰 행 삭제), 상위 실패 502 |
| GET | `/api/mail/microsoft/messages/{messageId}` | 세션 쿠키 | 200 `MailBody`(Graph `body`, HTML이 `cid:`를 가리키면 `attachments?$filter=isInline eq true`의 인라인 이미지도). `messageId`가 `^[A-Za-z0-9+/=_-]{1,512}$`가 아니면 400(`/`는 `%2F`로 보냄), 그 밖의 응답은 `GET /api/mail/microsoft`와 같다(없는 메시지 502, 이미지 실패는 이미지만 빠짐) |
| GET | `/api/mail/microsoft/connect` | 세션 쿠키 | state·PKCE를 `__Host-dashboard_ms_oauth`(10분)에 두고 Microsoft 동의 화면(`common` 테넌트, `offline_access https://graph.microsoft.com/Mail.Read`)으로 303. 미설정 503 |
| GET | `/api/mail/microsoft/callback` | `code`, `state` 또는 `error`, 세션 쿠키 | OAuth 쿠키 삭제 후 refresh token을 암호화 저장하고 `/?mail=ok&provider=microsoft#/mail`, 거부 `mail=denied`, 그 밖의 실패·세션 없음 `mail=failed`(모두 `&provider=microsoft`)로 303 |
| DELETE | `/api/mail/microsoft` | 세션 쿠키 | 204, 이 계정의 Microsoft 토큰 삭제. 없어도 204 |
| POST | `/api/mail/imap` | `ImapMailRequest { host, username, password }`, `Content-Type: application/json`(아니면 415), 본문 8KiB | 200 `MailBox`(`url`은 `''`, `id`는 UID). 호스트 형식·비공인 주소, 사용자 이름 1~320바이트·비밀번호 1~1024바이트가 아니거나 CR·LF·NUL 포함, 알 수 없는 필드는 400. 로그인 거부 403 `mail login failed`, 접속·TLS·프로토콜 실패·시간 초과 502. 클라이언트마다 분당 30회(429) |
| POST | `/api/mail/imap/messages/{uid}` | `ImapMailRequest`, 조건은 `POST /api/mail/imap`과 같음 | 200 `MailBody`. `uid`가 1~4294967295가 아니면 400, `INBOX`에 그 UID가 없으면 404 `mail not found`, 나머지 오류는 `POST /api/mail/imap`과 같다. 분당 30회 제한을 `POST /api/mail/imap`과 함께 센다 |
| GET | `/api/mail/image?url=<http(s) URL>` | 세션 쿠키 | 200 래스터 이미지(`Content-Type`은 검증한 형식, `Content-Security-Policy: default-src 'none'; sandbox`, `Cache-Control: private, max-age=86400`). URL 형식·포트(80·443 외)·사용자 정보·비공인 주소(리디렉트 포함)는 400, 상위 오류·200 아님·이미지 형식 아님·10MiB 초과는 502(상위 본문을 넘기지 않음). 클라이언트마다 분당 600회(429). IMAP 응답의 인라인 이미지는 `UID FETCH`의 `BODY.PEEK[<부분>]`로 HTML이 가리키는 것만 받는다 |

`/`은 홈페이지를 제공하며 미구현 `/api/*`는 404다. 제거된 `/api/layout`은 410 Gone으로 응답해 구버전 탭이 이를 정상 빈 배치로 해석하지 않게 한다. 배치 읽기·쓰기 기능은 제공하지 않는다. Todo 입력은 본문 1MiB 제한을 포함해 오류 시 400, 없음 404다.

화면은 주소의 해시로 고른다(`web/src/lib/route.ts`). 주식 화면의 탭도 각자 해시를 가진다: 홈 `#/stocks`, 종목 `#/stocks/stock`(고른 종목은 `#/stocks/stock/<종목 코드>`), 보유 `#/stocks/holdings`, 매매 기록 `#/stocks/trades`, 일정 `#/stocks/schedule`. 탭을 바꾸거나 종목을 열면 기록이 하나 쌓여 브라우저 뒤로가기가 앞 탭으로 가고, 첫 탭에서 한 번 더 누르면 대시보드로 나간다. 해시는 서버로 가지 않으므로 새로 고침·직접 링크도 `/` 하나로 열린다.


- 수집 실패와 달리 검증된 빈 시간표 저장은 유효하다. 단순한 기본값으로 서버는 미저장 학기와 저장된 빈 학기를 구분하지 않고 `[]`를 반환한다. 별도 학기 상태 테이블은 만들지 않으며, 수집 실패는 배열이 아니라 오류로 전달한다.
- `GET /api/timetable` 목록에서 고르는 표시 학기는 `PUT /api/timetable-settings`로 계정별 저장하여 기기 사이에 공유한다. 수업 데이터 자체를 PUT하거나 재가져오지는 않는다. 현재 시간표 스키마는 미저장 학기와 빈 학기를 구분하지 않으므로 수업을 모두 지운 학기는 목록에서 빠진다.
- JSON 성공 응답은 `Content-Type: application/json`과 `json.NewEncoder`를 사용한다. 오류는 `http.Error`로 입력 400, 리소스 없음 404, 상위 실패 502를 반환한다.
- 외부 응답 원문을 클라이언트나 로그에 전달하지 않는다. 로그에는 비밀값·개인정보를 제거한 진단 정보만 남긴다.
- 인증 응답 4개는 `Cache-Control: no-store`다. 토큰 조회·저장용 공개 API, eclass 제출·발송 API는 제공하지 않는다. Calendar 쓰기는 위 세 API로 `primary` 일정만 다룬다.

## 5. ser8·외부 연동 장애

| 상황 | 표시·처리 |
|---|---|
| 페이지를 처음 열었고 캐시도 없음 | 시계·검색·모션은 동작한다. 자료 위젯은 미수집/설정 필요 상태, 링크는 빈 목록, 배치는 로컬 기본값을 표시한다. 가짜 학교·일정 데이터를 채우지 않는다. |
| ser8 또는 Tailscale 접속 실패 | 서버 자료는 마지막 캐시와 성공 시각·연결 오류를 표시한다. 날씨·학교 직접 조회는 별도로 실행한다. 저장 버튼의 실패와 미저장 입력을 명시한다. |
| Open-Meteo 실패 | 같은 위치의 이전 캐시·시각·오류를 표시한다. 위치를 변경했다면 이전 캐시를 초기화하고 새 위치의 미수집/오류 상태를 표시한다. |
| eclass 로그인 만료·파싱 실패 | eclass 스냅샷을 유지하고 로그인/연동 오류를 표시한다. FOR-S·날씨·서버 캐시는 지우지 않는다. |
| FOR-S 조회 실패·서버 저장 실패 | 이전 시간표를 유지하고 가져오기 실패를 표시한다. 실패 응답이나 미저장 새 학기를 기존 학기에 덮어쓰지 않는다. |
| 캐시 저장 실패 | 갱신 완료로 표시하지 않는다. UI가 이미 읽은 자료는 유지하고 로컬 저장 오류를 알린다. 다른 source 실행은 계속한다. |
| 위젯 렌더링 예외·알 수 없는 종류 | 그 자리만 오류/지원되지 않음으로 표시하고 다른 위젯과 저장된 배치 문서는 보존한다. |

갱신 실패는 캐시의 성공 시각을 바꾸지 않는다. 페이지가 열린 동안 독립적으로 갱신하며 학교 연동은 확인 전까지 표시만 한다.

## 6. 환경변수·인증 경계

- 서버와 홈페이지는 같은 출처를 사용한다. 학교 사이트는 CORS 및 세션 정책을 별도 확인해야 한다.
- 개인 데이터는 브라우저 저장소와 SQLite에 저장되므로 OS·브라우저 프로필 접근 통제에 의존한다.
- 접속 경로는 두 가지다. 공개 주소 `https://dash.eno74.party`는 Cloudflare Tunnel `ser8-dashboard`가 `http://100.88.225.5:8090`으로 연결하며, Cloudflare Access는 사용하지 않는다. 터널은 ser8 `dashboard` 사용자의 `systemctl --user` 서비스 `cloudflared`(linger 켬, 토큰은 `~/.config/cloudflared/tunnel.env`)로 돈다. tailnet 전용 주소 `https://ser8.tail2ba958.ts.net`은 `tailscale serve`로 연결한다. Google redirect URI는 공개 주소 하나이므로 로그인은 `dash.eno74.party`에서 한다. 고정 바인드 `100.88.225.5:8090`과 serve·터널 구성은 서로 의존하므로 함께 확인하고 임의로 바꾸지 않는다.

| 환경변수 | 상태·역할 |
|---|---|
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 필수. Google 웹 애플리케이션 OAuth 클라이언트 자격 증명 |
| `GOOGLE_REDIRECT_URL` | 필수. HTTPS·호스트·`/api/auth/callback` 경로가 필요. 예: `https://dash.eno74.party/api/auth/callback` |
| `DASHBOARD_TOKEN_KEY` | 필수. `openssl rand -base64 32`로 생성한 32바이트 키의 base64 값. 계정별 refresh token을 AES-256-GCM으로 암호화 |
| `DASHBOARD_DB` | SQLite 파일 경로. 비어 있으면 작업 디렉터리의 `dashboard.db` |
| `DASHBOARD_STOCKS_EMAIL` | 선택. 주식 기능 소유자 계정 이메일. 앞뒤 공백·대소문자를 무시하며 비우면 모든 주식 API는 403. SEC EDGAR 연락처로도 쓴다 |
| `DASHBOARD_STOCKS_MEMBERS` | 선택. 소유자 외에 주식 기능을 쓸 계정 이메일(쉼표 구분, 대소문자 무시). 시장 자료는 함께 쓰고 계좌·관심 종목은 각자 것만 본다 |
| `TOSS_CLIENT_ID`, `TOSS_CLIENT_SECRET` | 선택. 토스증권 Open API 자격 증명. 둘 다 있어야 토스 연동 사용. 시세·차트·국내 지수·환율·종목 목록만 조회한다 |
| `KIS_APP_KEY`, `KIS_APP_SECRET` | 선택. 한국투자증권 Open API 앱 키·시크릿. 둘 다 있어야 미국 지수(현재 값·일봉), 국내 종목 증권사 컨센서스(투자의견·목표주가·추정실적), 재무 지표(국내·미국 종목 시세, 미국 배당 권리) 사용. 계좌번호는 받지 않으며(시세 API에 필요 없음) 계좌 API는 부르지 않는다. 예전 `KIS_ACCOUNT`·`DASHBOARD_BROKER_KEY`는 읽지 않으므로 `server.env`에서 지워도 된다 |
| `TOSS_BASE_URL`, `KIS_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://openapi.tossinvest.com`, `https://openapi.koreainvestment.com:9443` |
| `DASHBOARD_WEB_DIR` | 정적 웹 빌드 경로. 비어 있으면 `web/dist` |
| `DORM_MEAL_BASE_URL` | 생활관 사이트 주소 재정의(테스트용). 비어 있으면 `https://housing.seoultech.ac.kr` |
| `ECOS_API_KEY` | 선택. 한국은행 ECOS Open API 인증키(ecos.bok.or.kr에서 무료 발급). 비우면 `/api/economy/indicators`는 503이고 보조 심리 지표의 반도체 물가는 `unconfigured`다. 키는 요청 경로에 들어가므로 URL과 요청 오류를 로그에 남기지 않고 ECOS `RESULT.CODE`만 남긴다. 바꾸면 다음 요청에서 새 키로 다시 받는다 |
| `UPBIT_BASE_URL`, `ECOS_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://api.upbit.com`, `https://ecos.bok.or.kr` |
| `ALPHAVANTAGE_API_KEY`, `DART_API_KEY`, `DATA_GO_KR_API_KEY` | 선택. 종목 일정 출처 키(각각 alphavantage.co, opendart.fss.or.kr, data.go.kr에서 무료 발급). 비우면 그 출처만 '설정 필요'다. `DART_API_KEY`는 국내 재무 지표(사업보고서 EPS·BPS·배당금)에도 쓰며, 비우면 그 값은 `not-configured`다. `DATA_GO_KR_API_KEY`는 보조 심리 지표(파생상품시세정보·지수시세정보, 각각 활용신청)에도 쓴다. 공공데이터포털 키는 인코딩·디코딩 키 어느 쪽이든 받는다. 모두 요청 주소에 들어가므로 URL과 요청 오류를 로그에 남기지 않는다 |
| `SEC_BASE_URL`, `SEC_DATA_BASE_URL`, `ALPHAVANTAGE_BASE_URL`, `DART_BASE_URL`, `DATA_GO_KR_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://www.sec.gov`, `https://data.sec.gov`, `https://www.alphavantage.co`, `https://opendart.fss.or.kr`, `https://apis.data.go.kr`. 종목 일정 요청은 리디렉션을 따르지 않는다(키가 다른 호스트로 가지 않게). SEC 요청의 `User-Agent`에는 `DASHBOARD_STOCKS_EMAIL`이 들어가 sec.gov에 전달된다 |
| `FRED_API_KEY` | 선택. FRED API 키(fred.stlouisfed.org에서 무료 발급). 비우면 시장 날씨 수집을 하지 않고 `/api/stocks/market-weather`는 `status: 'unconfigured'`, 보조 심리 지표의 미국 변동성 지수도 `unconfigured`다. 키는 요청 주소에 들어가므로 URL과 요청 오류를 로그에 남기지 않는다. 서버 시작 때 한 번 읽는다 |
| `FRED_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://api.stlouisfed.org`. 시장 날씨 요청은 리디렉션을 따르지 않는다 |
| `GOOGLE_SUGGEST_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://suggestqueries.google.com/complete/search` |
| `DEVEVENT_BASE_URL`, `DEVPOST_BASE_URL`, `DEVFOLIO_BASE_URL`, `UNSTOP_BASE_URL`, `MLH_BASE_URL`, `CONTESTKOREA_BASE_URL`, `LINKAREER_BASE_URL`, `THINKGOOD_BASE_URL`, `ALLCON_BASE_URL`, `WEVITY_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://raw.githubusercontent.com`(`/brave-people/Dev-Event/master/README.md`), `https://devpost.com`, `https://api.devfolio.co`, `https://unstop.com`, `https://www.mlh.com`, `https://www.contestkorea.com`, `https://api.linkareer.com`(GraphQL), `https://www.thinkcontest.com`, `https://www.all-con.co.kr`, `https://www.wevity.com` |
| `MICROSOFT_CLIENT_ID`, `MICROSOFT_CLIENT_SECRET`, `MICROSOFT_REDIRECT_URL` | 선택. Microsoft Entra 앱 등록(개인·조직 계정 모두) 자격 증명과 redirect URI(HTTPS, 경로 `/api/mail/microsoft/callback`, 예 `https://dash.eno74.party/api/mail/microsoft/callback`). 셋 중 하나라도 없거나 redirect가 틀리면 Microsoft 메일만 꺼지고(503) 변수 이름만 로그에 남긴다. refresh token은 `DASHBOARD_TOKEN_KEY`로 암호화 |
| `GOOGLE_GMAIL_BASE_URL`, `MICROSOFT_AUTH_BASE_URL`, `MICROSOFT_GRAPH_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://gmail.googleapis.com/gmail/v1`, `https://login.microsoftonline.com`, `https://graph.microsoft.com` |

보유·매매 기록은 개인정보이므로 모든 `/api/stocks/*` 조회·저장은 주식 계정에만 허용하고, 계좌 자료는 세션 계정 몫만 응답한다. 다른 계정의 보유 수량·계좌는 컨센서스·일정 응답으로도 드러나지 않는다. 토스 WTS 설정 > Open API에서 키를 발급하고 ser8 공인 IP를 허용 IP로 등록해야 한다. 한투는 IP 제한이 없다.

**시세 약관 검토(2026-11-22, 동작은 바꾸지 않음, 법률 자문 아님).** 두 증권사 모두 개인 고객용 Open API 약관에서 시세를 본인만 쓰게 하고 제3자 제공을 금지하며, 가족 예외는 없다.

- 토스증권 「오픈 API 서비스 이용 약관」(개정 2026. 8. 12., [약관](https://corp.tossinvest.com/ko/terms/v2?id=752), [PDF](https://home-files.tossinvest.com/files/notice/f05b4b41-e4f8-4600-9c29-5dd7bc38944b.pdf)) 제5조 ③ "고객은 회사에서 제공하는 시세(국내주식, 해외주식)정보를 개인투자자 본인의 매매 목적에 한하여 이용하여야 하며, 제 3 자에게 제공하거나 배포 또는 상업적으로 활용해서는 아니 된다." ② "고객은 자신의 보안코드(앱키, 시크릿키)가 유출 및 도용되지 않도록 관리해야 하고, 제 3 자에게 대여, 위임, 양도 또는 본인 이외의 제 3 자에게 누설해서는 아니 된다." ④ "법인 고객은 오픈 API 서비스 대상에서 제외된다. 법인 고객이 오픈 API 를 통해 시세 정보를 수신하고자 하는 경우, ㈜코스콤 등 시세 제공업체와 직접 계약을 체결하여야 한다."
- 한국투자증권 「오픈 API 서비스 이용 약관(고객)」(제정 2022.8.8., [약관](https://file.koreainvestment.com/Storage/customer/guide/regards/openAPI_service_customer.html), KIS Developers 게시본 동일) 제5조 ③ "고객은 회사에서 제공하는 시세(국내주식, 해외주식, 국내선물/옵션 등)정보를 고객이 직접 개발한 프로그램 등 개인의 업무에 한하여 이용해야 하며, 제3자에게 제공해서는 아니 된다." ② 보안코드 대여·위임·양도·누설 금지(토스와 같은 문구). ④ "회사가 약관 이행 여부를 점검하고자 할 경우 적극 협조하여야 한다."
- 가족 3명: 소유자 키로 받은 시세·차트·국내 지수(토스)와 미국 지수·증권사 컨센서스(한투)를 부모님 계정에 보여 주는 것은 문언상 '본인 이외의 제3자에게 제공'에 해당한다. 비공개·무료라는 점은 조항에 예외로 없다. 일봉 수집 기록과 지수 스파크라인도 같은 시세에서 나온 자료다. 컨센서스 중 종목추정실적은 한투 리서치센터의 자체 추정이라 약관의 '시세정보'에 드는지 문언상 분명하지 않으며, 같은 제한을 받는다고 보고 다룬다. 부모님이 각자 키를 발급해 자기 시세를 받는 방식만 약관 문언에 맞는다. 또 부모님이 자기 토스 키를 소유자가 운영하는 서버에 맡기는 것이 제5조 ②의 '위임·누설'로 해석될 여지도 있다(조항은 명확하지 않음).
- 남에게 열 때: 제3자 제공에 더해 토스는 '배포·상업적 활용'도 금지하고, 여러 사람에게 시세를 주려면 코스콤 등 시세 제공업체와 직접 계약하는 길만 안내한다(④). 공개 서비스로 열려면 시세는 정식 정보이용 계약을 맺은 출처로 바꾸거나 각 사용자가 자기 키로만 시세를 받게 해야 한다.
- 이 검토는 토스·한투 시세만 다룬다. SEC EDGAR·OpenDART·공공데이터포털·Alpha Vantage·업비트·ECOS의 이용 조건은 따로 확인하지 않았다.

서버 증권사 키는 서버 환경변수로만 읽고 시세 조회에만 쓴다. 발급 토큰은 서버 메모리에만 둔다. 키·토큰·증권사 응답 본문은 로그나 응답에 넣지 않는다. 로그에는 경로·HTTP 상태와 토스 `error.code` 또는 KIS `msg_cd`만 남긴다. 계좌 연결을 거둬들이기 전에 계정이 저장한 증권사 키는 `stock_broker_links.credentials`에 AES-256-GCM(키 `DASHBOARD_BROKER_KEY`, AAD `stock_broker_links:<user_id>:<broker>`) 암호문으로 남아 있으며, 서버는 이제 이 표와 `DASHBOARD_BROKER_KEY`를 읽지 않는다.

남은 위험: ① 수집 기록은 계정과 무관하게 한 벌이라, 한 계정이 종목을 새로 관심 종목에 넣으면 그 전에 다른 계정이 추적하며 쌓인 컨센서스 이력·일정을 곧바로 본다. 즉 '누군가 이 종목을 추적했다'는 사실은 추측할 수 있다(보유 수량·계좌는 드러나지 않는다). 소유자가 가족 사용에 한해 받아들였다(2026-11-22). 남에게 열 때는 계정별 추적 시작 시각 이후의 행만 보여 주도록 바꿔야 한다. ② 거둬들이기 전에 저장된 `stock_broker_links` 행(특히 주문 권한이 있는 한투 키)은 암호문으로 DB와 백업에 남는다. 연결 해제 경로가 없으므로 지우려면 소유자가 DB에서 직접 지우고, `server.env`의 `DASHBOARD_BROKER_KEY`를 함께 없애면 남은 암호문은 열 수 없다.

Google 인증 환경변수 4개가 없거나 형식이 잘못되면 DB를 열기 전에 서버 시작을 중단하며 오류에는 변수 이름만 표시한다. 로그인은 Google Calendar 범위 `https://www.googleapis.com/auth/calendar.events`(일정 읽기·쓰기)를 요청한다. 다시 로그인할 때 이 범위나 이전의 `calendar.events.readonly` 중 하나라도 받으면 refresh token을 저장한다. 읽기 전용 동의로 저장된 계정은 조회는 되지만 쓰기에서 Google이 `insufficientPermissions`로 거절하며, 서버는 403을 반환하고 위젯은 다시 연결을 안내한다. 서버는 SQLite의 계정별 암호화 refresh token으로 access token을 발급받아 계정별 메모리에만 두고 `primary`를 조회·변경한다. refresh token이 없거나 복호화할 수 없거나 `invalid_grant`이면 해당 토큰 행을 삭제하고 403을 반환한다. 다른 상위 실패는 502이며 기존 토큰을 유지한다. 테스트용 주소 재정의는 `GOOGLE_AUTH_URL`(기본 `https://accounts.google.com/o/oauth2/v2/auth`), `GOOGLE_TOKEN_URL`(기본 `https://oauth2.googleapis.com/token`), `GOOGLE_USERINFO_URL`(기본 `https://openidconnect.googleapis.com/v1/userinfo`), `GOOGLE_CALENDAR_BASE_URL`(기본 `https://www.googleapis.com/calendar/v3`)이다.

앱 인증은 Google 로그인과 세션 쿠키로 처리한다. 시작화면의 시계·검색·날씨는 로그인 없이 동작하며 링크는 로그인한 계정의 것만 표시한다. 대시보드는 로그인 패널을 제공하고 계정 자료는 서버에서 세션으로 제한한다. 이미 계정이 있는 Google 계정은 항상 로그인하고, 새 계정은 `DASHBOARD_ALLOWED_EMAILS`(쉼표 구분, 대소문자 무시)에 있는 이메일만 만들 수 있다. 목록에 없으면 계정을 만들지 않고 `login=failed`로 돌려보낸다. 로그인은 state·PKCE와 확인된 이메일을 사용한다. 세션 쿠키는 `__Host-dashboard_session`, OAuth 임시 쿠키는 `__Host-dashboard_oauth`이며 둘 다 `Secure`·`HttpOnly`·`SameSite=Lax`·`Path=/`, Domain 없음으로 설정·삭제한다. 세션은 30일, OAuth 쿠키는 10분이며 세션은 15일 미만 남았을 때 연장하되 처음 로그인한 때로부터 90일을 넘기지 않는다. DB에는 세션 쿠키의 SHA-256 해시만 저장한다. 쓰기 요청은 동일 출처 검사와 SameSite로 보호한다. `Origin`이 없는 쓰기는 세션 쿠키가 없거나 `Sec-Fetch-Site: same-origin`일 때만 받는다. 상위 주소 재정의 환경변수(`GOOGLE_*_URL`, `DORM_MEAL_BASE_URL`)는 HTTPS(테스트용 loopback HTTP 포함)만 받고 아니면 기본값을 쓴다. 모든 응답에 `frame-ancestors 'none'` CSP, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: same-origin`을 붙인다. 서버는 헤더 10초·요청 30초·응답 60초·유휴 120초 타임아웃을 둔다. 학식 상위 실패는 2분간 502로 기억하고 상위 요청은 한 번에 하나만 보낸다.

공개 주소는 인터넷에 노출되며 개인 데이터는 앱의 Google 로그인과 세션으로 보호한다. tailnet 경로에는 ACL이 적용되며, IP 바인드 자체가 사용자 인증을 대신하지 않는다. 계정 자료가 없는 식단은 앱 로그인 없이 제공한다. 웹 클라이언트에 공통 비밀 키를 내장하지 않는다. 계정 전환·로그아웃·401에서는 계정 캐시만 지우고 계정별·기기별 배치는 보존한다.

메일 비밀값 경계: Gmail은 앱 로그인과 분리된 메일 전용 Google 동의(`https://www.googleapis.com/auth/gmail.readonly`)로 받은 refresh token을 Gmail 계정마다 `gmail_tokens`에 AES-256-GCM(AAD `gmail_tokens:<user_id>:<google_sub>`)으로 저장한다. 로그인은 Gmail 범위를 요청하지 않는다. Microsoft는 `Mail.Read`를 요청한다. 미리보기와 연 메일의 본문을 위해 본문을 읽을 수 있는 범위를 쓰므로, DB와 `DASHBOARD_TOKEN_KEY`가 함께 새면 연결된 메일함 전체를 읽을 수 있다(사용자 선택). 서버는 목록에는 본문을 미리보기 200자로만 줄여 응답하고, 본문 전체는 사용자가 연 메시지 하나만 응답하며 둘 다 저장·기록하지 않는다. Microsoft 토큰은 `microsoft_tokens`에 AES-256-GCM(AAD `microsoft_tokens:<user_id>`)으로 저장하고 Microsoft가 새 refresh token을 주면 바꿔 저장한다. 네이버·IMAP 앱 비밀번호는 서버에 저장하지 않는다. 브라우저가 IndexedDB `dashboard-mail`에 꺼낼 수 없는(`extractable: false`) AES-GCM 키로 암호화해 두고 `POST /api/mail/imap`·`POST /api/mail/imap/messages/{uid}` 본문으로만 보낸다. 이 방식은 저장소 파일 복사는 막지만 같은 출처에서 실행되는 스크립트(XSS·확장 프로그램)는 막지 못하므로 계정 비밀번호가 아닌 앱 비밀번호만 안내한다. 그래서 메일 HTML은 같은 출처의 문서에 직접 넣지 않고 스크립트가 돌지 않는 `sandbox` 틀에만 넣는다. 메일 요약(보낸 사람·제목·미리보기)은 계정 캐시이며 로그아웃·계정 전환·401에서 지운다. 연 메일의 본문은 메일 화면의 메모리에만 있고 화면을 떠나거나 계정이 바뀌면 사라진다.

공개 엔드포인트는 클라이언트마다 1분 고정 창으로 요청 수를 제한하고, 넘으면 `429`와 `Retry-After`를 보낸다. 로그인(`/api/auth/login`·`/api/auth/callback` 합산)은 20회, 식단(`/api/meals`)은 60회다. 제한은 프로세스 메모리에만 있어 재시작하면 초기화된다. 클라이언트 구분 기준(`ratelimit.go` `clientIP`): cloudflared와 `tailscale serve`는 ser8 안에서 돌므로 프록시 요청은 `100.88.225.5`나 loopback에서 온다. 이 두 주소에서 온 연결에만 `CF-Connecting-IP`를 믿고, 다른 상대는 소켓 주소로 구분한다. `tailscale serve`로 온 요청은 `CF-Connecting-IP`가 없어 ser8 주소 하나로 묶인다. tailnet 사용자가 이 헤더를 꾸며 자기 구분 기준을 바꿀 수는 있지만 tailnet은 ACL로 믿는 범위다. 서버 타임아웃은 헤더 읽기 10초, 요청 읽기 30초, 응답 쓰기 60초, 유휴 연결 120초다.

## 7. 새 위젯 추가 절차 — 현재 구현 계약

1. `widgets/<type>`에 표시 컴포넌트를 둔다. 기존 캐시를 사용하면 source나 API를 추가하지 않는다. 제목·여백·스크롤은 대시보드의 `WidgetFrame`(공통 `Card` 뼈대)이 맡고, 위젯은 본문만 그린다. 미수집·빈 자료는 `CardState`로 표시한다.
2. `widgets/registry.ts`에 `{ type, title, component, minSize }`를 등록하고, `lib/layoutConfig.ts`의 `DASHBOARD_LAYOUT.slots`에 `{ widget: '<type>', w, h }`로 기본 자리와 크기를 적는다. 시계처럼 데이터 수집이 없는 위젯은 표시 파일, 등록, 자리 한 줄씩으로 추가한다.
3. 새 인스턴스에 UUID를 발급하고 `WidgetInstance`·화면 구간별 `GridItem`을 이 계정·기기의 배치 문서(`dashboard:layout:<accountId>`)에 추가한다. 기기별 위젯 설정(달력 보기, 생활관)은 `instance.config`에 둔다. 시간표의 표시 학기·eclass 과목 연결은 계정별 `TimetableSettings`에 둔다. 위젯마다 자체 캐시 복사본을 만들지 않으며 데이터 대상(학기·생활관)이 다르면 캐시 키를 분리한다.
4. 새 데이터 연동이 필요한 경우에만 독립 source와 모델·캐시 키를 정의한다.
5. 권한·외부 조회 부작용·비밀값 경계와 미수집/오래된 캐시/연동 실패/렌더링 실패를 확인한다. README 밖 의존성이 필요하면 추가 전에 묻는다.
6. 일반 버튼은 `.pill` 계열을 명시한다. 달력·식단 탭·시간표 블록처럼 독자 모양이 필요한 버튼은 클래스를 붙이지 않고 위젯 CSS에서 꾸민다. 끌기 동작은 `usePointerDrag`로 포인터 수명주기만 공유하고 재정렬·크기 조절 판단은 위젯에 둔다.
7. 구현 시 문서·스키마·타입을 함께 동기화한다. 웹 compile·test와 실제 UI를 확인하고, Go 변경은 gofmt·vet 및 존재하는 테스트를 `httptest`로 검증한다.

서버 인증, 외부 사이트 파서, OAuth 발급 절차, 위젯 시스템과 배포는 구현·운영 단계와 구분한다.

## 배포

Windows에서 `powershell -ExecutionPolicy Bypass -File scripts/deploy.ps1`을 실행한다(PowerShell 7이면 `pwsh -File`). 기본값은 ser8의 `dashboard.service`에 맞춘 `-SshHost dashboard@ser8 -RemoteDir /home/dashboard/dashboard-web-sZSNs3WV -Binary dashboard-web-ser8-linux-amd64 -Unit dashboard -GoArch amd64`다.

1. `npm --prefix web run build`로 `web/dist`를 만든다.
2. `GOOS=linux CGO_ENABLED=0`으로 `cmd/server`를 빌드한다(SQLite 드라이버가 순수 Go라 교차 빌드된다).
3. `<RemoteDir>/<Binary>.new`, `<RemoteDir>/web/dist.new`로 올린 뒤 한 번의 ssh에서 교체하고 `sudo systemctl restart <Unit>`을 실행한다. 직전 웹 빌드는 `web/dist.old`에 남는다.

systemd 유닛은 `WorkingDirectory=<RemoteDir>`, `ExecStart=<RemoteDir>/<Binary>`이고 비밀값은 `EnvironmentFile=<RemoteDir>/server.env`로만 주입한다. 스크립트는 `server.env`와 `dashboard.db`를 건드리지 않는다.

## Vaultwarden

비밀번호 금고는 대시보드가 아니라 ser8의 Vaultwarden이 맡고, 대시보드에는 링크 목록의 바로가기 하나만 둔다. 구성은 `scripts/vaultwarden-setup.sh` 하나로 만든다. PowerShell에는 `<` 리디렉션이 없으므로 스크립트를 `scp`로 ser8 홈에 올린 뒤 `ssh -t dashboard@ser8 "sudo bash ~/vaultwarden-setup.sh"`로 실행하고, 끝나면 복사본을 지운다.

- 로그인 셸이 없는 전용 계정 `vaultwarden`의 rootless podman 컨테이너다. Quadlet 사용자 유닛 `vaultwarden.service`이고, linger를 켜서 재부팅 후 자동으로 시작한다. 이미지는 `podman-auto-update`가 갱신한다.
- `127.0.0.1:8222`에만 바인드하고, `tailscale serve`가 `https://ser8.tail2ba958.ts.net:8443`(tailnet 전용)으로 연결한다. tailnet ACL이 8443을 본인 기기에만 열어야 한다는 전제는 '6절' 인증 결정과 같다.
- 데이터는 `/home/vaultwarden/data`(700)에 있다. Vaultwarden 백업은 아직 없다. 대시보드 DB는 서버가 하루 한 번 `backups/`에 5일치 보관한다.
- 가입은 첫 계정을 만든 뒤 `SIGNUPS=false`로 다시 실행해 닫았다. 초대·비밀번호 힌트·관리자 페이지(`ADMIN_TOKEN`)는 쓰지 않는다.

## Google 로그인 설정

1. Google Cloud 콘솔에서 **웹 애플리케이션** OAuth 클라이언트를 만든다. 승인된 redirect URI는 `https://dash.eno74.party/api/auth/callback`이며 `GOOGLE_REDIRECT_URL`과 일치해야 한다.
2. 데이터 액세스 범위에 `openid`·`email`·`https://www.googleapis.com/auth/calendar.events`를 설정한다. 앱이 테스트 상태이면 사용할 Google 계정을 테스트 사용자에 추가한다.
3. ser8의 `server.env`에 `GOOGLE_CLIENT_ID`·`GOOGLE_CLIENT_SECRET`·`GOOGLE_REDIRECT_URL`·`DASHBOARD_TOKEN_KEY`를 설정한다. 암호화 키는 `openssl rand -base64 32`로 생성하고 실제 값은 저장소·로그에 남기지 않는다.
4. 첫 업데이트 전에 `dashboard.db`를 백업한다. 계정 도입 전 자료는 DB에 남지만 어느 계정에도 자동 귀속되지 않으며 API에서 보이지 않는다. 이미 계정에 귀속된 자료는 변경하지 않는다.

OAuth 앱은 Google 심사 없이 '프로덕션'으로 게시한다. 민감한 범위(`calendar.events`)를 심사받지 않았으므로 동의 화면에 'Google에서 확인하지 않은 앱' 경고가 나오며 고급 → 계속으로 진행한다. 미심사 앱은 사용자 100명까지만 허용되고, 테스트 사용자 목록 대신 `DASHBOARD_ALLOWED_EMAILS`가 새 계정을 제한한다. '테스트' 상태에서 받은 refresh token은 7일 뒤 만료되므로 게시 후 각 계정이 위젯의 'Google 캘린더 연결'로 한 번 다시 동의한다. 비밀번호 변경·접근 해제·6개월 미사용으로 토큰이 폐기되면 캘린더는 403을 반환하며 같은 방법으로 다시 연결한다. 캘린더 권한 없이도 앱 로그인은 가능하다. `DASHBOARD_TOKEN_KEY`를 바꾸면 기존 토큰을 복호화할 수 없어 각 계정이 다시 연결해야 한다.

## 주식 계정 설정

1. 가족 계정이 Google 로그인으로 계정을 만들 수 있도록 `DASHBOARD_ALLOWED_EMAILS`에 넣고, 주식 기능을 쓸 계정을 `DASHBOARD_STOCKS_MEMBERS`에 쉼표로 넣는다.
2. 지금 주식 기능은 분석 전용이다. 증권사 계좌 연결은 없으며 각 계정은 보유 탭에서 직접 입력 계좌와 매매를 기록한다. 계좌 연결을 거둬들일 때 `stock_broker_links`는 지우지 않았다(남은 위험 ② 참고).

## Gmail·Microsoft 메일 설정

1. Google Cloud 콘솔의 같은 OAuth 클라이언트에 승인된 redirect URI `https://dash.eno74.party/api/mail/gmail/callback`을 추가하고 Gmail API를 사용 설정한다. `gmail.readonly`는 제한된 범위라 미심사 앱 경고가 나온다(동의 화면 데이터 액세스에 등록하려면 심사용 사유가 필요해 등록하지 않았다). 메일 화면의 `계정 추가` → Gmail에서 연결할 Google 계정을 고른다(로그인 계정과 달라도 되며 `DASHBOARD_ALLOWED_EMAILS`와 무관).
2. Microsoft Entra 관리 센터 → 앱 등록에서 '모든 조직 디렉터리의 계정 및 개인 Microsoft 계정'으로 웹 앱을 만들고 redirect URI `https://dash.eno74.party/api/mail/microsoft/callback`을 등록한다. API 권한에 Microsoft Graph 위임 `Mail.Read`·`offline_access`를 추가하고 클라이언트 암호를 만든다.
3. ser8 `server.env`에 `MICROSOFT_CLIENT_ID`·`MICROSOFT_CLIENT_SECRET`·`MICROSOFT_REDIRECT_URL`을 넣고 서비스를 재시작한다. 클라이언트 암호는 만료일이 있으므로 만료 전에 새로 만들어 바꾼다.
4. 네이버는 2025-11-19부터 POP3·IMAP·SMTP에 2단계 인증과 애플리케이션 비밀번호만 받는다(평소 로그인 비밀번호는 `NO [AUTH] … Authentication failed`로 거부되어 메일 화면에 `메일 서버가 로그인을 거부했습니다`로 보인다). 네이버 ID → 보안설정에서 2단계 인증을 켜고 애플리케이션 비밀번호 관리에서 12자리 비밀번호를 만든다. 네이버 메일 → 환경설정 → POP3/IMAP 설정에서 IMAP/SMTP 사용을 '사용함'으로 저장한다(저장 확인 창이 떠야 켜진 것이다). 메일 화면에는 아이디 또는 전체 주소와 그 애플리케이션 비밀번호를 넣는다.
