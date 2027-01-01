# 계층·모듈 경계

이슈 #1의 계층·모듈 경계 문서다. 데이터 계약은 [데이터 모델](data-model.md)을 따른다. 아래의 목표 API와 연동 중 구현되지 않은 항목은 계획이다.

## 1. 현재 저장소와 요청의 차이

| 항목 | 확인한 현재 상태 / 설계와의 구분 |
|---|---|
| 서버 | `cmd/server/main.go`가 라우트 표와 설정·DB 열기·수집기 시작을 맡고, 기능은 `cmd/server`의 리소스 파일과 `internal/<기능>` 패키지에 있다('서버 경계'). `net/http`, 고정 바인드 `<서버의 tailnet 주소>:8090`이다. |
| 영속화 | Todo, 링크, 메모와 시간표는 계정별로 embed된 `internal/store/schema.sql`을 적용한 SQLite에 저장한다. 대시보드 배치는 계정별·기기별 브라우저 저장소에 둔다. DB 경로는 `DASHBOARD_DB`, 기본값은 작업 디렉터리의 `dashboard.db`다. |
| 웹 | 일반 홈페이지의 시작화면과 대시보드가 브라우저 캐시를 사용한다. 학교 연동은 아직 검증되지 않았다. |
| 스택 | Vite·React·react-grid-layout·TypeScript·Vitest와 Go SQLite 드라이버를 사용한다. |
| 운영 | `scripts/deploy.ps1`로 서버에 배포한다('배포' 절). tailnet 안에서만 열린다: 서버는 `tailscale serve`가 보낸 연결만 받고, 계정은 그 연결에 실린 tailnet 로그인으로 정한다(6절). 로그인 화면은 없다. |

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
- Google Calendar는 계정이 연결한 Google 계정의 `primary`를 조회하고, 달력 위젯에서 일정을 추가·수정(제목·장소·시간만)·삭제·다른 날로 이동한다. 반복 일정은 해당 회차만 바뀐다.

자체 서버의 메모·링크 저장과 FOR-S 결과 저장은 허용한다. **외부 시스템에 대한 조회 전용**이라는 제한과 구분한다.

## 3. 모듈과 연동 격리

`web/`은 홈페이지, 위젯, 브라우저 저장소 및 독립 서버·날씨 source를 포함한다. `cmd/server/`와 `internal/`의 기능 패키지가 기존 API와 정적 파일을 제공한다. FOR-S 저장 HTML은 브라우저에서 파싱한다. eclass 강의실 이동은 `web/src/widgets/eclassCourses.ts`가 맡는다. 새 탭을 먼저 `/ilos/cls/st/co/eclass_room2.acl?KJKEY=<과목 ID>…`(GET, 로그인 세션에 과목 지정)으로 보내고 0.4초 뒤 `/ilos/cls/st/submain/submain_form.acl`로 보낸다. 다른 사이트의 POST·iframe 요청은 SameSite 기본값 때문에 eclass 로그인 쿠키가 붙지 않아 직전 과목이 열리는 것을 Orca 브라우저에서 확인했고, 최상위 GET 이동으로 바꿔 과목이 정확히 열리는 것을 확인했다. 학교 로그인 세션은 그 브라우저의 eclass 쿠키뿐이며 앱은 읽지 않는다.

과목별 강의실 번호(`A`+숫자)는 가져온 시간표 항목에 저장된 과목코드·강좌번호로 자동 계산하고, 사용자가 직접 입력한 번호(번호 또는 `KJKEY=`가 들어 있는 주소)가 있으면 그것을 쓴다. 정규식에 맞는 번호만 저장·전송한다. 표시 학기와 학기별 과목명→ID 직접 연결은 계정별 `TimetableSettings`로 저장하며 같은 계정의 모든 기기에서 공유한다. 학교 로그인 세션은 공유하지 않으므로 해당 브라우저에서 eclass에 로그인해야 하며, 모바일에서도 동작한다.

- 로그인 페이지가 HTTP 200으로 와도 정상 빈 데이터로 취급하지 않는다. 응답 형식 변경·필수 필드 누락도 수집 실패다.
- 외부 조회가 메시지 읽음·출석 같은 상태를 바꾸는지 확인하고, 상태를 바꾸는 요청은 사용하지 않는다.
- 한 연동의 오류는 다른 연동으로 전파하지 않는다. 파서 테스트 자료에 개인정보·쿠키·토큰을 넣지 않는다.
- 주식 기능(시세·차트·실시간 체결, 종합 등급·백테스트, 컨센서스·재무 지표·수급·종목 일정·뉴스·공시·시장 날씨·보조 심리 지표 수집과 토스증권·한국투자증권·FRED·OpenDART·Alpha Vantage·공공데이터포털·SEC EDGAR·FINRA 연동)은 별도 서비스 Eno74/stocks로 옮겼다(2026-11-30 운영 전환, 이 저장소의 코드는 #104에서 지움). 대시보드는 그 서비스로 가는 링크와 요약 카드만 두며('주식 서비스' 절), 증권사·시세 키를 갖지 않고 시장 자료를 수집하지 않는다. 예전 주식 표는 DB에 남아 있다([데이터 모델](data-model.md) '주식 표 정리').
- 업비트(`crypto.go`)와 한국은행 ECOS(`internal/economy/economy.go`)는 공개 시세·통계 조회만 하며 파일 하나씩에 격리한다. 업비트는 키 없이 시세 API만 부르고 주문·계정 API는 부르지 않는다. 두 API는 로그인한 모든 계정에 열려 있고 `DASHBOARD_STOCKS_EMAIL`과 관계없다.
- GitHub(`internal/githubrepos`)는 공개 저장소의 REST API `GET`만 부른다(저장소, 열린 PR, 최신 릴리스, 최근 커밋). `GITHUB_TOKEN`이 있으면 `Authorization`에 넣고, 없으면 토큰 없이 부른다. 한도가 다 되면(403·429와 `X-RateLimit-Remaining: 0` 또는 `Retry-After`) 풀리는 시각(최대 1시간)까지 아무 요청도 보내지 않고 마지막 자료와 `rate_limited`를 준다. 응답의 주소는 `https://github.com/`으로 시작하는 것만 넘긴다. 토큰·응답 본문·저장소 이름은 로그에 남기지 않고 상태 코드만 남긴다.
- 공모전 목록(`hackathons.go`, 처음 해커톤만 다룰 때의 이름 유지)은 출처마다 파일 하나(`hackathons_<출처>.go`)에 격리하며 모두 로그인·키 없는 조회 전용이다. Dev-Event는 `brave-people/Dev-Event` `README.md` 원문의 월별 섹션 `대회` 항목, Devpost는 공개 목록 JSON(온라인·모집 중/예정), Devfolio는 공개 검색 API(POST, 신청 중·예정), Unstop은 공개 검색 API(모집 중, 최대 5쪽 300건), MLH는 시즌 페이지(`/seasons/<연도>/events`)에 들어 있는 JSON을 읽으며 이 다섯 출처의 항목은 분야가 `hackathon`이다. 콘테스트코리아는 전 분야 공모전 목록 HTML(접수중·예정, 마감 순 500개로 접수중 전체), 링커리어는 공개 GraphQL(모집 중 공모전 4쪽 400건으로 전체와 `해커톤`·`hackathon` 검색, 500개, 참가 대상·게시 시각 포함)을 읽는다. 씽굿은 목록 JSON(POST, 접수중, 쪽 크기가 10으로 고정이고 초당 5쪽쯤만 답해 전체 약 290건은 제한 시간에 못 받으므로 마감이 가까운 1~5쪽과 최신 공고 1~10쪽을 한 번에 동시에), 올콘은 목록 JSON(POST form, 마감 순, 1쪽을 받은 뒤 최대 12쪽까지 동시에, 광고 행이 쪽마다 반복되어 ID로 중복 제거), 위비티는 목록 HTML(접수중 1~8쪽 약 120건)을 읽는다. 위비티 목록에는 날짜가 없어 마감일을 서울 기준 오늘 + `D-N`일(날짜만)로 계산하고 시작일은 비운다. 새 세 출처의 링크는 받아 온 주소와 무관하게 공개 사이트 주소로 만들며, 첫 쪽 실패·구조 변경만 출처 실패이고 뒤쪽 실패는 건너뛴다. 출처의 분야 이름을 `ContestField`로, 대상 이름(`누구나`·`제한없음` → 셋 다, `대학` → 대학생, `일반`·`직장` → 일반인, 초·중·고·청소년 → 청소년)을 `ContestTarget`으로 옮기며, 제목에 해커톤이 들어가면 `hackathon`을 더한다. 한 출처가 실패하거나 형식이 바뀌어도 다른 출처는 표시되며, 실패한 출처는 서버 메모리의 이전 목록을 유지한다. 서버도 이전 목록이 없으면 브라우저가 그 출처의 아직 끝나지 않은 이전 항목을 유지한다.
- 공모전 출처 요청(`hackathonClient`)은 인증서 체인을 마저 채워 검증한다(`hackathons_tls.go`). 올콘처럼 서버가 중간 인증서를 보내지 않으면 브라우저처럼 인증서의 CA Issuers 주소에서 발급자 인증서를 한 번 내려받아 메모리에 두고, 시스템 루트와 접속한 호스트 이름으로 다시 검증한다. 내려받은 인증서는 중간 인증서로만 쓰므로 신뢰하지 않는 체인을 통과시키지 않는다.
- 같은 공모전 합치기(`hackathons_dedupe.go`): 먼저 제목에 적힌 마감 시각(`(~11. 23.(월) 17:00)`)이 출처 마감과 같은 날이고 더 이르면 그 시각을 마감으로 쓴다. 끝난 항목은 빼되 오늘 끝난 항목은 합치기에 넣어, 17:00에 마감한 출처가 날짜만 주는 출처의 같은 공모전도 닫게 한다. 키는 제목을 소문자로 바꾸고 앞머리 `[주최]`·`【…】`와 괄호 메모(`(~11/26)`·`(내용수정)`)를 지운 뒤(지우면 키가 너무 짧아질 때는 남김) 연도(`20NN년`)·회차(`제 N 회`)를 지우고 글자·숫자만 남긴 것이다(6글자 이상). 마지막 날(서울)이 하루 이내로 차이 나는 항목 중 ① 키가 같거나(같은 출처의 중복 게시 포함) ② 출처가 다르고 한 키가 다른 키를 포함하며 짧은 쪽이 12글자 이상이거나 ③ 출처가 다르고 주최가 같으며(법인 표기 `(주)` 등 무시, 한쪽이 다른 쪽을 포함해도 같음) 키의 두 글자 묶음 유사도(Dice)가 0.7 이상이고 서로 다른 종류(`사진`과 `영상` 등)를 말하지 않으면 하나로 묶는다. 주최가 다른 비슷한 이름(`경상일보 신춘문예`·`경인일보 신춘문예`)은 묶지 않는다. 대표는 출처 우선순위(`devevent, devpost, devfolio, unstop, mlh, linkareer, thinkgood, contestkorea, allcon, wevity`)가 가장 높은 항목이고 나머지는 `others`에 들어간다. 분야·대상은 합집합, 주최·상금·장소·무료 여부는 대표 값이 비었을 때만 채우고, 마감은 대표와 같은 날인 항목 중 가장 이른 시각, `addedAt`은 묶음에 `0`이 있으면 `0`, 아니면 가장 이른 값이다.
- 처음 본 시각·마감 변경(`hackathons_seen.go`): 출처를 실제로 새로 받아 왔을 때만 SQLite `contest_seen`에 기록하고(그 출처의 첫 추적이면 `first_seen = 0`), 응답의 `addedAt`·`previousEnd`(최근 14일 안에 바뀐 마감의 이전 값)를 채운다. `addedAt`은 처음 본 시각이지만, 출처가 준 게시 시각(링커리어 `createdAt`, 씽굿 `putup_sdt`)이나 없으면 접수 시작이 그보다 7일 넘게 이르면 그 시각을 쓴다(오래된 공고가 늦게 목록에 들어와도 새 공고가 되지 않게). DB 오류는 로그만 남기고 `0`·`null`로 응답을 계속한다. 상위 요청 중에는 트랜잭션을 열지 않는다.
- 메일은 공급자마다 파일 하나(`mail_gmail.go`, `mail_microsoft.go`, `mail_imap.go`)에 격리하고 공통 응답 모양(`MailBox`, `MailBody`)과 미리보기·문자셋 정리(`mailPreview`, `charsetText`)만 `mail.go`에 둔다. 모두 받은편지함 조회 전용이며 목록 응답에는 본문 대신 앞부분 한 줄 미리보기(평문, 공백 정리, 200자)만 넣고, 메일 화면에서 연 메시지 하나만 본문 전체(`MailBody`: 첫 `text/html`, 없으면 첫 `text/plain` 부분, 4MiB까지)를 받는다. 첨부는 받지 않는다. Gmail은 로그인과 별개인 메일 전용 Google 연결(`gmail_tokens`, 계정당 5개까지, 로그인 Google 계정이 아니어도 됨)로 `INBOX` 라벨의 안 읽은 수와 최근 20개 메시지의 `format=metadata`(From·Subject와 Gmail `snippet`)를 읽고, 연 메시지는 `format=full`(첨부는 `attachmentId`로만 오고 받지 않음)로 읽는다. Microsoft는 Graph `me/mailFolders/inbox`의 `unreadItemCount`와 최근 20개(`id,subject,from,receivedDateTime,isRead,webLink,bodyPreview`)를 읽고, 연 메시지는 `me/messages/{id}?$select=body`로 읽는다. IMAP은 `EXAMINE INBOX`(읽기 전용)로 열어 `UNSEEN` 수와 마지막 20개의 `ENVELOPE`·`FLAGS`·`UID`·`BODYSTRUCTURE`를 받고, 첫 `text/plain`(없으면 `text/html`) 부분의 앞 4KiB만 `BODY.PEEK[<부분>]<0.4096>`으로 받는다. 연 메시지는 다시 로그인해 `EXAMINE` 후 그 UID의 `BODYSTRUCTURE`와 첫 `text/html`(없으면 `text/plain`) 부분을 `BODY.PEEK[<부분>]<0.6291456>`으로 받는다. 어느 쪽도 `\Seen`이 바뀌지 않는다. 전송 인코딩(base64·quoted-printable)과 문자셋을 풀고, 미리보기는 HTML을 태그·`script`·`style`을 버린 텍스트로 바꾼 뒤 줄인다. 한 공급자의 실패는 다른 공급자 요청에 영향을 주지 않는다.
- 연 메일의 HTML 본문(`web/src/mail/mailHtml.ts`, `MailPage.tsx`의 `MailHtmlFrame`)은 `DOMParser`로 파싱해 `script`·`iframe`·`object`·`embed`·`link`·`meta`·`base`·SVG `animate`·`set` 등과 `on*`·`ping`·`srcset`·`poster` 속성을 지우고, 링크(`a`·`area`)는 `http:`·`https:`·`mailto:` 주소만 남겨 `target=_blank`·`rel="noopener noreferrer"`로 바꾼다(새 탭은 sandbox를 벗어나므로 `javascript:` 링크가 남으면 안 된다). `img src`는 `cid:`면 `MailBody.images`의 `data:` 이미지로, 래스터 `data:image/…`는 그대로, `http(s)`는 `/api/mail/image?url=`로 바꾸고 그 밖은 지운다. 틀은 `sandbox="allow-same-origin allow-popups allow-popups-to-escape-sandbox"`(스크립트·양식·상위 이동 없음)이고 `srcdoc`에는 CSP `default-src 'none'; img-src data: <출처>/api/mail/image; font-src data:; style-src 'unsafe-inline'`(이미지는 서버를 거쳐서만, 글꼴·외부 스타일 같은 추적 차단)와 referrer 끄기만 있는 빈 문서를 넣는다. 틀이 열리면 검사한 노드를 문자열로 되돌리지 않고 `importNode`로 그대로 옮기므로, 다시 파싱하면서 지운 요소가 되살아나는(mXSS) 일이 없다. 기본 보기는 `bgcolor`·`background` 속성과 인라인·스타일시트의 `background`·`background-color`·`background-image`를 지워 메일이 읽기 창 바탕에 놓이게 하고, 계산된 글자색의 상대 휘도가 0.25 미만이면 색상은 두고 밝게 바꾼다(이미지는 그대로). '원래 배경으로 보기'는 배경을 지우지 않고 흰 바탕 틀로 다시 연다. `allow-same-origin`은 페이지가 틀을 채우고 높이를 재기 위한 것이며 틀 안에서는 스크립트가 돌지 않는다. 틀은 내용 높이만큼 커지고 읽기 창이 스크롤한다.
- 메일 원격 이미지(`mail_image.go`, `GET /api/mail/image`): 서버가 대신 받아 보내므로 보낸 사람에게 브라우저의 쿠키·referrer·주소가 가지 않는다(열람 사실은 서버 주소로 드러날 수 있다). `http`·`https`의 80·443 포트만, 사용자 정보 없는 URL만 받는다. 해석한 주소가 하나라도 공인 주소가 아니면 거절하고(IMAP과 같은 `publicMailAddr`), 검사한 IP로 직접 접속하며, 리디렉트는 3번까지 매번 같은 검사를 하고 `Referer`를 지운다. 응답은 200과 래스터 이미지 형식(`image/png`·`jpeg`·`gif`·`webp`·`avif`·`bmp`, SVG 제외)만 10MiB까지 넘기고, `Content-Security-Policy: default-src 'none'; sandbox`와 `nosniff`를 붙인다. URL은 로그에 남기지 않는다.
- IMAP 접속 대상(`mail_imap.go`): 포트는 993(암시적 TLS, 인증서·호스트 이름 검증)만 쓴다. 호스트는 IP 리터럴이 아닌 소문자 도메인 이름만 받고, 해석한 주소가 하나라도 공인 주소가 아니면(loopback·사설·링크 로컬·CGNAT `100.64.0.0/10`·ULA·멀티캐스트·미지정) 400으로 거절한다. 검사한 IP로 직접 접속해 DNS 재바인딩을 막는다. 연결·로그인·조회 전체는 20초 안에 끝나야 한다. 비밀번호는 요청 처리 중 메모리에만 있고, 호스트·사용자 이름·비밀번호·IMAP 응답 원문은 로그에 남기지 않는다.

### 서버 경계

서버는 조립을 맡는 `cmd/server`(`package main`)와 기능별 `internal/<기능>` 패키지로 나뉜다. 어느 쪽이든 **리소스 1개 = 파일 1개**다.

| 패키지 | 맡는 일 |
|---|---|
| `cmd/server` | `main.go`: 설정·DB 열기·라우트 표·수집기 시작·`http.Server`. `tailscale serve`의 연결만 받는 리스너(`listen.go`, `peer_linux.go`), 정적 제공(`static.go`), origin 검사(`origin.go`), 백업(`backup.go`)과 아직 패키지로 옮기지 않은 리소스 파일(`todo.go`, `link.go`, `memo.go`, `timetable*.go`, `crypto.go`, `suggest.go`, `meals.go`) |
| `internal/oauth` | 캘린더·메일이 같이 쓰는 OAuth 핵심: Google 클라이언트(`Load`, `AuthURL`, `PostToken`, `UserinfoURL`), refresh token 봉인(`Sealer`의 `Seal`·`Open` + `Google`·`Gmail`·`Microsoft`, 표와 행마다 AAD가 다르다), PKCE state 쿠키(`NewPKCE`, `CallbackVerifier`, `SetCookie`), 메모리 access token 캐시(`AccessTokens`). 클라이언트 비밀값과 토큰 키는 이 패키지 밖으로 나가지 않는다 |
| `internal/auth` | tailnet 로그인으로 계정 정하기: `tailscale serve`가 붙인 `Tailscale-User-Login`이 `DASHBOARD_TAILNET_LOGINS`에 있으면 그 이메일의 계정을 찾고(없으면 만든다) 아니면 403. 모든 요청에 거는 `Gate`, 다른 모든 라우트의 계정 확인 `Authed`, `GET /api/auth/me`(`Register`) |
| `internal/calendar` | Google Calendar(`/api/calendar/*`, `Register`). 캘린더 동의(`connect`·`callback`)가 저장한 `google_tokens`로 읽고 쓴다 |
| `internal/mail` | 메일 전부(`/api/mail/*`, `Register`): `mail.go`(공통 응답·`Server`·라우트), `mail_gmail.go`, `mail_microsoft.go`(Microsoft 클라이언트 설정도 여기), `mail_imap.go`, `mail_image.go`. 파일 이름은 옮기기 전 그대로다 |
| `internal/ratelimit` | 1분 고정 창 요청 제한(`New`, 연결 상대별 `Wrap`, 키별 `Accept`) |
| `internal/store` | SQLite 열기(`store.Open`), embed한 `schema.sql` 적용과 예전 스키마 이전 |
| `internal/shared` | 모든 기능이 쓰는 작은 도우미: `WriteJSON`, `InternalError`, `EnvOr`(상위 주소 재정의), `Seoul`, `DateLayout`, `NowMillis` |
| `internal/stockslink` | 별도 주식 서비스로 가는 링크(`GET /api/stocks-link`)와 소유자용 요약 전달(`GET /api/stocks-summary`, `Register`). `Load`가 `DASHBOARD_STOCKS_URL`(비우면 `https://stocks.eno74.party`)을 읽는다('주식 서비스') |
| `internal/linkstatus` | 링크 상태 점(`GET /api/links/status`, `Register`, `Run`, 링크 저장 뒤 `CheckSoon`): 모든 계정의 `monitor = 1` 링크 주소를 겹치지 않게 모아 주소마다 5분에 한 번, 10초 제한으로 `HEAD`(400 이상이면 `GET` 한 번, 본문은 읽지 않음)를 보낸다. 리디렉션은 따르지 않고 응답으로 친다. 동시에 4개 호스트, 같은 호스트는 차례로 묻는다. 서버가 묻으므로 tailnet·내부 주소도 확인된다. 결과(상태 코드·응답 시간)는 메모리에만 두고 로그에 남기지 않는다 |
| `internal/customapi` | 사용자 API 위젯의 출처(`/api/custom-apis*`, `Register`): 계정이 저장한 주소를 서버가 `GET`으로 가져온다(10초 제한, 압축을 푼 뒤 1MiB까지, 2xx JSON만). tailnet·내부 주소도 허용하며 리디렉션은 같은 scheme·호스트로 3번까지만 따른다(헤더의 키가 다른 호스트로 가지 않게). 요청 헤더 값은 `oauth.Sealer`로 봉인해 두고 브라우저에는 `hint`만 준다. 응답은 출처마다 `ttlSeconds`(실패는 그와 30초 중 짧은 것) 동안 메모리에 캐시하고, 같은 출처의 동시 요청은 하나로 모은다. 캐시에 없는 가져오기는 계정마다 1분에 30번까지(넘으면 429). 주소·헤더·응답은 로그에 남기지 않는다. 템플릿(경로로 값 고르기, 목록)은 브라우저가 적용하며 스크립트를 실행하지 않는다 |
| `internal/economy` | ECOS 주요 통계(`GET /api/economy/indicators`) |
| `internal/githubrepos` | 고른 GitHub 공개 저장소 요약(`GET /api/github/repos`, `Register`). 메모리에만 저장소별 캐시(최대 200개, 오래 안 쓴 것부터 버림) |
| `internal/hackathons` | 공모전 목록(`GET /api/hackathons`), 계정별 표시(`/api/contest-marks`), 공모전 하네스('공모전 하네스' 절: `harness_export.go` 자료 검사, `harness.go` ssh 받기·저장·`/api/contest-harness`·`RunHarness`·새로고침 받기 `PullHarnessSoon`, `harness_alerts.go` 바뀐 것 알림·`/contest` 답 `HarnessAnswer`, `harness_panel.go` 공모전 봇 패널의 보기 `HarnessPanel`, `harness_host.go` 자료에 실린 VM 상태 검사·저장·`VMReading`, `harness_finals.go` 최종 PDF 검사·스레드 첨부·내려받기). 출처 파일(`hackathons_<출처>.go`)과 `testdata/`도 함께 옮겼고 파일 이름은 그대로다 |
| `internal/serverstatus` | 서버 컴퓨터 상태(`/api/server-status*`, `Register`, '서버 상태' 절): `serverstatus.go`(설정·라우트·수집 주기·소유자 확인), `collect.go`(`/proc`·`/sys`·statfs 읽기), `gpu.go`(그래픽카드), `units.go`(감시 서비스와 상태 변화 기록), `backup.go`(서버 백업), `judge.go`(판정 `Judge`·기준값), `freeze.go`(멈춤의 징후: 부하·큰 프로세스·Orca 응답), `history.go`(1분 샘플), `processes.go`(메모리 상위 프로세스), `alerts.go`(알림 판단 `SendAlerts`와 `/status` 답 `Summary`), `vm.go`(공모전 VM의 보기와 판정, `WatchVM`). `main.go`가 `go Run()`으로 수집을 시작한다 |
| `internal/discord` | 디스코드 봇 둘('디스코드 봇' 절): 서버 상태 봇과 공모전 봇은 이름·아이콘·토큰이 다른 별도 Discord 애플리케이션이다. `discord.go`(설정 `LoadStatus`·`LoadContest`, 자기 채널로 보내는 `Post`, 자기 명령만 덮어쓰는 guild 명령 등록 `RegisterCommands`), `gateway.go`·`websocket.go`(봇마다 여는 gateway 연결 `StartGateway`: 명령과 버튼(interaction)을 여기로 받고, 공모전 봇은 `DISCORD_CONTEST_GATEWAY=1`이면 스레드의 글도 읽는다), `interactions.go`(받은 interaction에 답하기: 답을 쓰는 함수 묶음 `Answers`, 소유자 확인, Discord 사용자별 요청 제한, interaction 콜백으로 답 보내기), `panel.go`(공모전 봇이 채널에 하나 두고 고쳐 쓰는 패널 메시지 `KeepPanel`·`Update`, 보기 버튼, 호출자가 보기를 쓰는 `Embed`), `contest_controls.go`(공모전 스레드 알림 `ThreadAlert`·닫기 `CloseThread`와 명령 버튼), `thread_messages.go`(공모전 스레드에 쓴 소유자의 글을 `answer`로 보낸다). 무엇을 말할지는 모르고 `main.go`가 넘긴 함수로 보낸다. 봇 토큰은 이 패키지 밖으로 나가지 않는다 |
| `internal/testutil` | 기능 패키지 테스트가 같이 쓰는 요청 도우미(`Authed` 대역, `OAuth` 테스트 클라이언트, 쿠키 검사). 테스트만 import한다 |

의존 방향은 `cmd/server` → `internal/<기능>` → `internal/store`·`internal/shared`다. 기능 패키지는 다른 기능 패키지를 import하지 않는다. `calendar`·`mail`은 `oauth`를 같이 쓰고 서로 import하지 않는다. `auth`는 DB만 쓴다. `serverstatus`·`hackathons`와 `discord`도 서로 모른다: `main.go`가 `serverstatus.WatchVM`에 `hackathons.VMReading`(형식은 `shared.VMReading`)을 넘기고, `main.go`의 `startDiscord`가 서버 상태 봇의 `Post`를 `serverstatus.SendAlerts`에 넘기고, 공모전 봇의 `KeepPanel`에 `hackathons.HarnessPanel`(보기를 `*discord.Embed`에 쓴다. `Embed`가 `hackathons.HarnessCard` 인터페이스를 채운다)과 `PullHarnessSoon`을 넘긴 뒤 공모전 봇의 `Post`와 패널의 `Update`를 `hackathons.SendHarnessAlerts`에 넘기며, `main`이 서버 상태 봇의 `StartGateway`에 `discord.Answers{Status: serverstatus.Summary}`를, 공모전 봇의 `StartGateway`에 `discord.Answers{Contest: hackathons.HarnessAnswer}`를 넘긴다. 계정 확인은 `auth`에 있으므로 기능 패키지는 `Register(mux, authed)`로 `auth.Authed`를 받아 자기 라우트를 등록한다. 핸들러 모양은 `func(w http.ResponseWriter, r *http.Request, uid int64)`다. 요약 카드처럼 계정 확인이 더 있으면 패키지가 핸들러 안에서 한다.

DB를 사용하는 핸들러는 그 패키지의 서버 구조체(`cmd/server`의 `*server`, `internal/hackathons`의 `*hackathons.Server` 등)의 메서드로 만들고 DB·설정을 주입한다. 흐름은 핸들러의 입력 해석 → 리소스별 처리 → SQL 또는 외부 API다. 단순 CRUD를 위한 별도 서비스·저장소 인터페이스 계층은 만들지 않는다. 공유 로직이 실제로 필요해질 때만 분리한다.

DB·상위 API가 꺼져도 다른 리소스의 요청을 불필요하게 묶어 실패시키지 않는다. 핸들러 검증은 `httptest`로 하며 운영 서버 전용인 Go 서버를 `go run`으로 실행하지 않는다.

## 4. API: 현재 구현과 설계의 구분

### 구현된 서버 API

Todo, 링크, 메모와 시간표는 SQLite를 사용하며 모든 조회·수정은 요청의 tailnet 로그인으로 정한 계정으로 한정한다. 허용된 tailnet 로그인(`DASHBOARD_TAILNET_LOGINS`)이 없는 요청은 정적 파일·식단을 포함한 모든 경로에서 403 `tailnet login not allowed`다(6절). 다른 계정의 Todo·메모 ID는 404로 처리한다. 대시보드 배치 API는 없다(배치는 계정별·기기별 브라우저 저장소). 아래 표의 요청 칸은 그 밖의 입력만 적는다.

| 메서드 | 경로 | 요청 | 응답 |
|---|---|---|---|
| GET | `/api/auth/me` | 없음 | 200 `Account { id, email }`: 요청의 tailnet 로그인으로 정한 계정(`email`이 그 로그인). 허용되지 않은 로그인 403 |
| GET | `/api/quota` | 지정된 tailnet 로그인·기기의 같은 출처 조회만 | 200 사용 한도([데이터 모델](data-model.md) ‘사용 한도’). 비활성·다른 기기 404, 허용되지 않은 로그인 403. 저장하지 않음 |
| GET | `/api/todos` | 없음 | 200 `Todo[]` |
| POST | `/api/todos` | `{title, done?}` (`id`는 서버가 발급) | 201 `Todo` |
| PATCH | `/api/todos/{id}` | `{title?, done?}` | 200 `Todo` |
| DELETE | `/api/todos/{id}` | 없음 | 204 |
| GET | `/api/links` | 없음 | 200 `Link[]` |
| GET | `/api/links/status` | 없음 | 200 `LinkStatus[]`: 계정의 `monitor`인 링크 주소 중 서버가 확인한 것의 최근 결과(순서 없음, 아직 확인하지 않은 주소는 빠짐). 다른 계정의 주소는 없다 |
| PUT | `/api/links` | `Link[]` | 204, 배열 순서대로 전체 교체. `icon`이 허용 형식·크기(데이터 모델 `Link`)가 아니면 400. 본문은 4MiB까지 |
| GET | `/api/memo/sections` | 없음 | 200 `MemoSection[]`, `position` 순 |
| POST | `/api/memo/sections` | `{name}` | 201 `MemoSection`, 빈 본문으로 맨 뒤에 추가 |
| PATCH | `/api/memo/sections/{id}` | `{name?, body?, position?}` | 200 `MemoSection`, 순서 변경도 원자적으로 반영 |
| DELETE | `/api/memo/sections/{id}` | 없음 | 204 |
| GET | `/api/timetable` | 없음 | 200 `string[]`, 저장된 수업이 있는 학기 목록을 최신 학기부터 반환. 내용은 변경하지 않음 |
| GET | `/api/timetable/{semester}` | 없음 | 200 `TimetableEntry[]`(`subjectCode`·`section` 포함), 미저장 학기도 빈 배열 |
| PUT | `/api/timetable/{semester}` | `TimetableEntry[]` | 204, 해당 학기만 전체 교체. `subjectCode`는 6자리·`section`은 5자리 숫자 또는 빈 문자열이며 형식이 틀리면 400, 생략하면 `''` |
| GET | `/api/timetable-settings` | 없음 | 200 `TimetableSettings { semester: string \| null, eclassCourses: {학기: {과목명: ID}} }`, 미저장 시 `{"semester":null,"eclassCourses":{}}` |
| PUT | `/api/timetable-settings` | `TimetableSettings`, 본문 최대 64KiB | 204, 계정의 표시 학기·eclass 과목 연결 전체 교체. JSON·학기 형식 오류, 누락·null인 `eclassCourses`, 빈 과목명, `A`+숫자가 아닌 ID는 400 |
| GET | `/api/theme` | 없음 | 200 `Theme { mode, hue, accent, background, contrast }`, 미저장 시 `null` |
| PUT | `/api/theme` | `Theme`, 본문 최대 1KiB | 204, 계정의 색 테마 전체 교체. 필드 누락·알 수 없는 필드, `mode`가 `dark`·`light`가 아님, `hue` 0–359 밖, `accent`가 소문자 `#rrggbb`가 아님, `background`가 `sky`·`plain`이 아님, `contrast` 0–100 밖, 정수가 아닌 수는 400 |
| GET | `/api/calendar/connect` | 없음 | state·PKCE를 `__Host-dashboard_calendar_oauth`(10분)에 두고 Google 동의 화면(`https://www.googleapis.com/auth/calendar.events`, `access_type=offline`, `prompt=select_account consent`)으로 303. redirect URI는 `GOOGLE_REDIRECT_URL` |
| GET | `/api/calendar/callback` | `code`, `state` 또는 `error` | OAuth 쿠키 삭제. 동의가 캘린더 범위와 refresh token을 주면 이 계정의 `google_tokens`를 바꿔 저장한다. 성공·거부·실패 모두 `/#/dashboard`로 303(실패한 단계는 로그에만 남고, 저장되지 않았으면 위젯이 다시 연결을 안내한다) |
| GET | `/api/calendar/events?days=14&past=40` | `days` 1~60(기본 14): 지금부터 며칠 뒤까지. `past` 0~62(생략하면 지금부터): 서울 날짜로 며칠 전 0시부터 | 200 `CalendarEvent[]`, 해당 계정의 `primary` 캘린더를 서울 날짜별 종일 일정 우선·시간 일정은 실제 시작 시각 순으로 반환. 반복 일정은 인스턴스로 펼침. 캘린더 미연결·권한 만료 403, 상위 실패 502, `days`·`past` 오류 400 |
| POST | `/api/calendar/events` | `CalendarEventInput { title, start, end, allDay, location }`, `Content-Type: application/json`(아니면 415), 본문 최대 64KiB | 201 `CalendarEvent`. 제목 공백·500자 초과, 장소 1000자 초과, `allDay`와 맞지 않는 형식(종일 `YYYY-MM-DD`, 아니면 RFC 3339), `end`가 `start` 이후가 아니면 400. 제목이 `(제목 없음)`이면 Google에 제목을 보내지 않아 제목 없는 일정으로 남는다. 미연결이거나 저장된 권한에 쓰기 범위가 없으면 403, 상위 실패 502 |
| PATCH | `/api/calendar/events/{id}` | `CalendarEventInput` | 200 `CalendarEvent`. 제목·장소·시간만 바꾸고 설명·참석자 등은 유지. `id`는 `[A-Za-z0-9_]` 1~1000자(아니면 400). 없거나 삭제된 일정 404, 그 밖은 POST와 같음 |
| DELETE | `/api/calendar/events/{id}` | 없음 | 204. 오류는 PATCH와 같음 |
| GET | `/api/stocks-link` | 모든 계정 | 200 `StocksLink { url: string }`: 주식 서비스의 origin(끝 `/` 없음, `DASHBOARD_STOCKS_URL` 또는 기본값 `https://stocks.eno74.party`). 웹은 이 주소로 주식 위젯의 링크를 만들고 `#/stocks…` 주소를 서비스의 같은 화면으로 옮긴다 |
| GET | `/api/stocks-summary` | `DASHBOARD_STOCKS_EMAIL` 소유자만 | 200 `StocksSummary`: 서버가 주식 서비스의 `GET /api/summary`를 `Authorization: Bearer <DASHBOARD_STOCKS_SUMMARY_TOKEN>`으로 불러 계약의 필드만 넘긴다(관심 종목 최대 20개, 모르는 값은 `null`, 계약 밖 `weather`·`grade`는 `null`, 기호·통화가 없는 행은 뺌). 성공 1분·실패 15초 서버 캐시, 한 번에 한 요청, 시간 초과 5초, 리디렉트를 따르지 않는다. 소유자가 아닌 계정 403(서비스를 부르지 않는다), 토큰 미설정·32자 미만 503, 서비스 실패(401·429·503·5xx·시간 초과·형식 오류) 502. 토큰과 서비스 응답 본문은 응답·로그에 남기지 않고 실패 단계와 상태 코드만 로그에 적는다 |
| GET | `/api/crypto/tickers?markets=KRW-BTC,KRW-ETH` | 1~20개, `^(KRW\|BTC\|USDT)-[A-Z0-9]{1,15}$`, 중복 없음 | 200 `CryptoTicker[]` 요청 순서대로. 서버가 목록별로 3초(실패 10초) 캐시한다. 형식 오류 400, 업비트에 없는 마켓이 하나라도 있으면 404, 상위 실패 502 |
| GET | `/api/economy/indicators` | 없음 | 200 `EconomyIndicator[]` ECOS 100대 통계지표 순서대로. 서버가 1시간(실패 2분) 캐시한다. `ECOS_API_KEY` 미설정 503, 상위 실패(잘못된 키·한도 초과 포함) 502 |
| GET | `/api/github/repos?repos=owner/a,owner/b` | 모든 계정. `owner/name` 1~10개(대소문자 무시 중복은 뺌) | 200 `GithubRepoReport[]` 요청 순서대로. 저장소마다 따로 실패한다: 없는(비공개 포함) 저장소는 `error: "not_found"`·`summary: null`, 한도 초과 `rate_limited`, 그 밖의 상위 실패 `upstream`이고 마지막 자료(`summary`, `fetchedAt`)는 그대로 둔다. 서버가 저장소마다 `GITHUB_TOKEN`이 있으면 5분, 없으면 1시간(실패 5분) 캐시한다. 형식 오류·개수 초과 400 |
| GET | `/api/search/suggest?q=` | `q` 0~200자(앞뒤 공백 제거) | 200 `string[]` Google 자동완성 추천 검색어 최대 8개, 빈 `q`는 Google에 묻지 않고 `[]`. 캐시하지 않고(`Cache-Control: no-store`) 검색어를 저장·기록하지 않는다. 200자 초과 400, 상위 실패 502 |
| GET | `/api/hackathons` | 없음 | 200 `HackathonList`, 모든 출처 항목을 합쳐 같은 공모전은 한 항목으로 묶고 `end`가 이른 순(끝난 항목 제외). 출처별로 1시간(실패 5분) 캐시하며 출처마다 8초 안에 받지 못하면 실패로 본다. 실패한 출처는 이전 목록을 쓰고 `failed`에 넣는다. 모든 출처가 실패했고 이전 목록도 없으면 502 |
| GET | `/api/contest-marks` | 없음 | 200 `ContestMark[]`(`title`·`url`·`end` 포함), `updatedAt` 내림차순 |
| PUT | `/api/contest-marks` | `{ "id": string, "status": "interested" \| "applied" \| "hidden" \| null, "title"?: string, "url"?: string, "end"?: string \| null }`, 본문 8KiB | 204. `status`가 `null`이거나 없으면 삭제이며 없는 표시를 지워도 204. `title`·`url`·`end`는 표시할 때의 공모전이며 비었거나 없으면 전에 저장한 값을 그대로 둔다. JSON 아님·뒤에 남는 데이터, 본문 8KiB 초과, `id`가 `^[a-z]{2,20}:.+$`에 안 맞거나 600바이트 초과, 알 수 없는 `status`, `title` 500자 초과, `url`이 https가 아니거나 1000바이트 초과, `end`가 날짜(`YYYY-MM-DD`)·RFC 3339가 아님, 계정당 2000개 초과(`too many marks`)는 400. 저장할 때 1년 지난 이 계정의 표시를 지운다 |
| POST | `/api/contest-harness/commands` | 소유자 계정·동일 출처 | 공모전 ID, UUID, 행동과 입력을 검증해 VM의 코드·메시지를 반환한다. 잘못된 입력 400, 다른 계정 또는 명령 연동 꺼짐 403 |
| GET | `/api/contest-harness` | 없음 | 200 `HarnessStatus`: 연동이 켜졌는지(`enabled`), 마지막 정상 자료(`snapshot`, 없으면 `null`, 공모전마다 지금 상태를 처음 본 시각 `since`)와 받은 시각 `pulledAt`, 마지막 받기 시각 `attemptedAt`과 실패 코드 `error`(성공이면 `null`), 연속 실패의 시작 `failingSince`. 소유자에게만 `canCommand`와 행동 목록을 보낸다 |
| PUT | `/api/contest-harness/approvals/{id}` | 소유자 계정·동일 출처 | `{"approved": boolean}`. `true`는 저장된 자료에서 게이트 통과인 공모전을 진행으로 고르고, `false`는 보류로 되돌린다. 204, 잘못된 입력 400, 다른 계정 또는 명령 연동 꺼짐 403, 게이트 통과가 아닌 공모전 404 |
| PUT | `/api/contest-harness/auto-start` | 소유자 계정·동일 출처 | `{"enabled": boolean}`. 자동 시작을 켜거나 끄고 멈춘 코드를 지운다. 켜면 받기를 하나 앞당긴다. 204, 잘못된 입력 400, 다른 계정 또는 명령 연동 꺼짐 403 |
| GET | `/api/contest-harness/finals/{id}/{sha256}` | 소유자 계정 | 저장된 자료에서 제출 승인 대기인 공모전의 `final_files`에 그 해시로 있고 받을 수 있는(15MB 이하) 최종 PDF를 그때마다 VM의 `fetch_final`로 받아 그대로 내려준다(`application/pdf`, `Content-Disposition: attachment`, `Cache-Control: no-store`, 저장하지 않음). `HEAD` 405, `Sec-Fetch-Site: same-origin`이 아니면 403, 잘못된 id·해시 400, 다른 계정 또는 명령 연동 꺼짐 403, 목록에 없거나 받을 수 없는 파일 404, VM이 내주지 않거나 해시가 다르면 502 |
| GET | `/api/server-status` | `DASHBOARD_STATUS_EMAIL` 소유자만 | 200 `ServerStatus`: 서버가 1분마다 읽은 최신 상태(판정·이유·기준값, CPU·부하, 메모리·스왑, 그래픽카드, 디스크, 켜진 시간, 네트워크, 온도, 감시 서비스, 서버 백업, 읽지 못한 부분). 요청이 읽기를 일으키지 않는다. 소유자가 아닌 계정 403, 서버 시작 직후 첫 읽기 전 503 |
| GET | `/api/server-status/history` | 같음 | 200 `ServerSample[]`: 지난 24시간의 1분 샘플(CPU·메모리·가장 찬 디스크·그래픽카드 사용률과 전용 메모리 퍼센트), 오래된 것부터. 소유자가 아닌 계정 403 |
| GET | `/api/server-status/processes` | 같음 | 200 `ServerProcess[]`: 상주 메모리(`VmRSS`)가 큰 프로세스 10개(사용자 계정 이름·`comm` 이름·바이트), 요청할 때 `/proc`에서 읽는다. 명령줄 인자는 읽지 않는다. 소유자가 아닌 계정 403 |
| GET | `/api/server-status/vm` | 같음 | 200 `VmStatus`: 공모전 VM('서버 상태' 절의 '공모전 VM'). 공모전 하네스 받기가 남긴 마지막 VM 상태(켜진 시간, CPU·부하, 메모리·스왑, 루트 디스크, 하네스 컨테이너)와 받은 시각, 마지막 받기의 시각·실패 코드, 온라인 여부, VM만의 판정·이유. 하네스 받기가 꺼져 있으면 `enabled: false`와 빈 값. 요청할 때 DB에서 읽는다. 소유자가 아닌 계정 403 |
| GET | `/api/server-status/vm/history` | 같음 | 200 `ServerSample[]`: 공모전 VM의 지난 24시간(`harness_host_samples`, 받기마다 하나라 약 5분 간격, 디스크는 `/`), 오래된 것부터. 하네스 받기가 꺼져 있으면 저장된 것만, 없으면 `[]`. 소유자가 아닌 계정 403 |
| GET | `/api/meals?dorm=kb` | `dorm`은 `kb`·`sunglim`·`surim`(기본 `kb`) | 200 `DormMenu`, 생활관 사이트(`/livng/dining/?foodtype=`)의 이번 주 식단. 서버가 학사별로 30분 캐시한다. `dorm` 오류 400, 상위 실패·구조 변경(식단 행 없음) 502 |
| GET | `/api/custom-apis` | 없음 | 200 `CustomApi[]`, 계정의 사용자 API 출처(`id` 순). 헤더는 `{ name, hint }`만, 값은 보내지 않는다 |
| POST | `/api/custom-apis` | `CustomApiInput { title, url, headers: { name, value }[], template, ttlSeconds }`, 본문 16KiB, 모르는 필드는 400 | 201 `CustomApi`. 형식 오류(데이터 모델 `CustomApi`), 헤더 이름이 토큰이 아니거나 겹치거나 `Host`·`Content-Length`·`Content-Type`·`Accept-Encoding`·연결 헤더·`Proxy-*`이면, 값에 제어 문자가 있거나 4096바이트를 넘으면, 헤더 16개·항목 20개·계정당 50개를 넘으면 400. `template.limit`·`ttlSeconds`는 0이면 10·300 |
| PUT | `/api/custom-apis/{id}` | `CustomApiInput`. `value`가 없는 헤더는 같은 이름으로 저장된 값을 유지. 주소의 scheme·호스트가 바뀌었거나 저장된 값이 없으면 400(저장된 키가 다른 호스트로 가지 않게) | 200 `CustomApi`, 캐시한 응답을 버린다. 다른 계정·없는 출처 404 |
| DELETE | `/api/custom-apis/{id}` | 없음 | 204, 없으면 404 |
| GET | `/api/custom-apis/{id}/data` | 없음 | 200 `{ fetchedAt, data }`: 서버가 가져온 JSON 그대로(`fetchedAt`은 서버가 가져온 시각, 캐시 중이면 그때). 상위 실패는 502이고 본문 대신 `X-Dashboard-Reason`에 원인 낱말(`timeout`·`dns`·`refused`·`tls`·`network`·`redirect`·`status-<코드>`·`too-large`·`not-json`)을 준다. 가져오기 제한 초과 429(`Retry-After`), 없음 404 |
| GET | `/api/mail/gmail` | 없음 | 200 `GmailAccount[] { id, email }`, 이 계정이 연결한 Gmail(연결 순). `id`는 Google 계정 id(`sub`, 숫자) |
| GET | `/api/mail/gmail/connect` | 없음 | state·PKCE를 `__Host-dashboard_gmail_oauth`(10분)에 두고 Google 동의 화면(`openid email https://www.googleapis.com/auth/gmail.readonly`, `access_type=offline`, `prompt=select_account consent`)으로 303. redirect URI는 `GOOGLE_REDIRECT_URL`(캘린더 콜백)과 같은 출처의 `/api/mail/gmail/callback` |
| GET | `/api/mail/gmail/callback` | `code`, `state` 또는 `error` | OAuth 쿠키 삭제. 확인된 이메일·`gmail.readonly` 허용·refresh token이 있으면 `(계정, sub)`로 UPSERT(같은 Gmail 재연결은 토큰 교체)하고 `/?mail=ok&provider=gmail#/mail`. 거부 `mail=denied`, 그 밖의 실패·6번째 Gmail은 `mail=failed`(모두 `&provider=gmail`). 캘린더의 `google_tokens`는 바꾸지 않는다. 미리보기 전에 `gmail.metadata`로 연결한 토큰은 계속 쓰며 그 Gmail의 `preview`는 `''`다 |
| GET | `/api/mail/gmail/{id}/inbox` | 없음 | 200 `MailBox`(최근 20개, 새것부터). 메시지 `url`은 `https://mail.google.com/mail/?authuser=<그 Gmail 주소>#all/<id>`. `id`가 `^[0-9]{1,64}$`가 아니면 400, 연결되지 않은 id 404, `invalid_grant`·복호화 실패(행 삭제)·범위 없음 403 `mail not connected`, 상위 실패 502 |
| GET | `/api/mail/gmail/{id}/messages/{messageId}` | 없음 | 200 `MailBody`(`format=full`, HTML이 가리키는 인라인 이미지는 첨부 API로). `id` 형식 오류나 `messageId`가 `^[A-Za-z0-9]{1,64}$`가 아니면 400, 연결되지 않은 id 404, `invalid_grant`·복호화 실패 403 `mail not connected`, 본문을 읽을 수 없는 동의(예전 `gmail.metadata`는 Gmail이 `forbidden`으로 거절)·범위 없음 403 `mail body needs reconnect`(웹은 'Gmail 다시 연결' 버튼을 보인다). 속도 제한 403·그 밖의 상위 실패(없는 메시지 포함) 502. 403의 Google `reason` 코드만 로그에 남긴다 |
| DELETE | `/api/mail/gmail/{id}` | 없음 | 204, 그 Gmail 토큰 삭제. 없어도 204, 형식 오류 400 |
| GET | `/api/mail/microsoft` | 없음 | 200 `MailBox`, `url`은 Graph `webLink`(https가 아니면 `''`). Microsoft 설정 없음 503 `microsoft mail not configured`, 미연결·`invalid_grant` 403 `mail not connected`(폐기된 토큰 행 삭제), 상위 실패 502 |
| GET | `/api/mail/microsoft/messages/{messageId}` | 없음 | 200 `MailBody`(Graph `body`, HTML이 `cid:`를 가리키면 `attachments?$filter=isInline eq true`의 인라인 이미지도). `messageId`가 `^[A-Za-z0-9+/=_-]{1,512}$`가 아니면 400(`/`는 `%2F`로 보냄), 그 밖의 응답은 `GET /api/mail/microsoft`와 같다(없는 메시지 502, 이미지 실패는 이미지만 빠짐) |
| GET | `/api/mail/microsoft/connect` | 없음 | state·PKCE를 `__Host-dashboard_ms_oauth`(10분)에 두고 Microsoft 동의 화면(`common` 테넌트, `offline_access https://graph.microsoft.com/Mail.Read`)으로 303. 미설정 503 |
| GET | `/api/mail/microsoft/callback` | `code`, `state` 또는 `error` | OAuth 쿠키 삭제 후 refresh token을 암호화 저장하고 `/?mail=ok&provider=microsoft#/mail`, 거부 `mail=denied`, 그 밖의 실패 `mail=failed`(모두 `&provider=microsoft`)로 303 |
| DELETE | `/api/mail/microsoft` | 없음 | 204, 이 계정의 Microsoft 토큰 삭제. 없어도 204 |
| POST | `/api/mail/imap` | `ImapMailRequest { host, username, password }`, `Content-Type: application/json`(아니면 415), 본문 8KiB | 200 `MailBox`(`url`은 `''`, `id`는 UID). 호스트 형식·비공인 주소, 사용자 이름 1~320바이트·비밀번호 1~1024바이트가 아니거나 CR·LF·NUL 포함, 알 수 없는 필드는 400. 로그인 거부 403 `mail login failed`, 접속·TLS·프로토콜 실패·시간 초과 502. 모든 요청을 합쳐 분당 30회(429) |
| POST | `/api/mail/imap/messages/{uid}` | `ImapMailRequest`, 조건은 `POST /api/mail/imap`과 같음 | 200 `MailBody`. `uid`가 1~4294967295가 아니면 400, `INBOX`에 그 UID가 없으면 404 `mail not found`, 나머지 오류는 `POST /api/mail/imap`과 같다. 분당 30회 제한을 `POST /api/mail/imap`과 함께 센다 |
| GET | `/api/mail/image?url=<http(s) URL>` | 없음 | 200 래스터 이미지(`Content-Type`은 검증한 형식, `Content-Security-Policy: default-src 'none'; sandbox`, `Cache-Control: private, max-age=86400`). URL 형식·포트(80·443 외)·사용자 정보·비공인 주소(리디렉트 포함)는 400, 상위 오류·200 아님·이미지 형식 아님·10MiB 초과는 502(상위 본문을 넘기지 않음). 모든 요청을 합쳐 분당 600회(429). IMAP 응답의 인라인 이미지는 `UID FETCH`의 `BODY.PEEK[<부분>]`로 HTML이 가리키는 것만 받는다 |

`/`은 홈페이지를 제공하며 미구현 `/api/*`는 404다. 제거된 `/api/layout`은 410 Gone으로 응답해 구버전 탭이 이를 정상 빈 배치로 해석하지 않게 한다. 배치 읽기·쓰기 기능은 제공하지 않는다. Todo 입력은 본문 1MiB 제한을 포함해 오류 시 400, 없음 404다.

화면은 주소의 해시로 고른다(`web/src/lib/route.ts`). 공모전 화면의 탭은 각자 해시를 가진다: 신청 `#/hackathons`, 진행 `#/hackathons/progress`, 확인 필요 `#/hackathons/attention`(모르는 하위 주소는 신청). 탭 막대는 `layout/PageTabs.tsx`다. 탭을 바꾸면 기록이 하나 쌓여 브라우저 뒤로가기가 앞 탭으로 가고, 첫 탭에서 한 번 더 누르면 대시보드로 나간다. 서버 상태 위젯에서 들어가는 자세히 보기는 `#/server`이고, 탭이 둘이다: 대시보드 서버 `#/server`(모르는 하위 주소도 이 탭), oracle(공모전 VM) `#/server/oracle`. 탭 이름 옆 점이 그 컴퓨터의 판정(정상·주의·문제)이다. 옛 주식 주소(`#/stocks…`)는 주식 서비스로 넘긴다('주식 서비스'). 해시는 서버로 가지 않으므로 새로 고침·직접 링크도 `/` 하나로 열린다.

빠른 검색(`web/src/palette/`)은 모든 화면 위에 뜨는 모달 `<dialog>`다. `CommandPalette.tsx`가 `window`의 keydown에서 `/`·Ctrl/⌘+K(검색)와 `?`(단축키 도움말)를 받고, 입력 칸(`input`·`textarea`·`select`·편집 가능 요소)에 쓰는 중이거나 한글 조합 중이면 무시한다. 항목은 이 브라우저의 캐시(`links`, `todos`, `memo`, `timetableSettings`, 현재 학기 시간표)로 바로 만들고, 열 때 그 캐시들을 한 번 갱신한다. 항목 목록과 검색은 `paletteItems.ts`(대소문자·전각 무시, 모든 단어 포함, 제목 일치 먼저, 최대 50개)다. 할 일·메모로 가기는 `lib/jump.ts`에 요청을 남기고 대시보드로 이동하며, 그 항목을 가진 위젯(`TodoWidget`, `MemoWidget`)이 항목을 화면 가운데로 스크롤하고 한 번 깜빡인 뒤 요청을 지운다. 위젯이 탭 묶음의 숨은 탭에 있으면 `GroupWidget`이 그 탭을 연다. 5초 안에 받는 위젯이 없으면 요청은 버린다.


- 수집 실패와 달리 검증된 빈 시간표 저장은 유효하다. 단순한 기본값으로 서버는 미저장 학기와 저장된 빈 학기를 구분하지 않고 `[]`를 반환한다. 별도 학기 상태 테이블은 만들지 않으며, 수집 실패는 배열이 아니라 오류로 전달한다.
- `GET /api/timetable` 목록에서 고르는 표시 학기는 `PUT /api/timetable-settings`로 계정별 저장하여 기기 사이에 공유한다. 수업 데이터 자체를 PUT하거나 재가져오지는 않는다. 현재 시간표 스키마는 미저장 학기와 빈 학기를 구분하지 않으므로 수업을 모두 지운 학기는 목록에서 빠진다.
- JSON 성공 응답은 `Content-Type: application/json`과 `json.NewEncoder`를 사용한다. 오류는 `http.Error`로 입력 400, 리소스 없음 404, 상위 실패 502를 반환한다.
- 외부 응답 원문을 클라이언트나 로그에 전달하지 않는다. 로그에는 비밀값·개인정보를 제거한 진단 정보만 남긴다.
- 인증 응답 4개는 `Cache-Control: no-store`다. 토큰 조회·저장용 공개 API, eclass 제출·발송 API는 제공하지 않는다. Calendar 쓰기는 위 세 API로 `primary` 일정만 다룬다.

## 5. 서버·외부 연동 장애

| 상황 | 표시·처리 |
|---|---|
| 페이지를 처음 열었고 캐시도 없음 | 시계·검색·모션은 동작한다. 자료 위젯은 미수집/설정 필요 상태, 링크는 빈 목록, 배치는 로컬 기본값을 표시한다. 가짜 학교·일정 데이터를 채우지 않는다. |
| 서버 또는 Tailscale 접속 실패 | 서버 자료는 마지막 캐시와 성공 시각·연결 오류를 표시한다. 날씨·학교 직접 조회는 별도로 실행한다. 저장 버튼의 실패와 미저장 입력을 명시한다. |
| Open-Meteo 실패 | 같은 위치의 이전 캐시·시각·오류를 표시한다. 위치를 변경했다면 이전 캐시를 초기화하고 새 위치의 미수집/오류 상태를 표시한다. |
| eclass 로그인 만료·파싱 실패 | eclass 스냅샷을 유지하고 로그인/연동 오류를 표시한다. FOR-S·날씨·서버 캐시는 지우지 않는다. |
| FOR-S 조회 실패·서버 저장 실패 | 이전 시간표를 유지하고 가져오기 실패를 표시한다. 실패 응답이나 미저장 새 학기를 기존 학기에 덮어쓰지 않는다. |
| 캐시 저장 실패 | 갱신 완료로 표시하지 않는다. UI가 이미 읽은 자료는 유지하고 로컬 저장 오류를 알린다. 다른 source 실행은 계속한다. |
| 위젯 렌더링 예외·알 수 없는 종류 | 그 자리만 오류/지원되지 않음으로 표시하고 다른 위젯과 저장된 배치 문서는 보존한다. |

갱신 실패는 캐시의 성공 시각을 바꾸지 않는다. 페이지가 열린 동안 독립적으로 갱신하며 학교 연동은 확인 전까지 표시만 한다.

## 6. 환경변수·인증 경계

- 서버와 홈페이지는 같은 출처를 사용한다. 학교 사이트는 CORS 및 세션 정책을 별도 확인해야 한다.
- 개인 데이터는 브라우저 저장소와 SQLite에 저장되므로 OS·브라우저 프로필 접근 통제에 의존한다.
- 접속 경로는 tailnet 하나다: `https://<서버>.<tailnet>.ts.net`을 `tailscale serve`가 `http://<서버의 tailnet 주소>:8090`으로 연결한다. 인터넷에서 닿는 주소는 없다. 서버는 로그인 없이 `tailscale serve`가 요청에 붙이는 `Tailscale-User-Login`(요청한 기기의 tailnet 사용자. serve는 클라이언트가 보낸 같은 이름의 헤더를 지우고 붙인다)을 계정으로 믿는다. 이 헤더는 serve를 거치지 않으면 누구나 꾸밀 수 있으므로, 서버는 연결을 받을 때 상대가 **서버 안의 root 소유 소켓**(tailscaled)인지 확인하고 아니면 한 바이트도 읽지 않고 닫는다(`cmd/server/listen.go`·`peer_linux.go`): `/proc/net/tcp`에서 그 연결의 상대 소켓 행을 찾아 `uid`가 0이고, 연결된 상태이며, 프로세스가 아직 쥐고 있는(inode가 0이 아닌) 소켓일 때만 받는다. 프로세스가 이미 닫은 소켓은 커널이 uid 0으로 보여 주므로 inode를 함께 본다. 그래서 대시보드와 같은 계정으로 도는 cloudflared(예전 공개 주소의 터널), 서버의 다른 계정, 포트로 직접 들어온 tailnet 기기(다른 컴퓨터라 행이 없다)는 모두 거절되고, 거절은 1분에 한 줄 `refused a connection from uid N on this machine` 또는 `refused a connection that is not from this machine`으로 남는다. 받기 전에 상대가 이미 닫은 연결(브라우저가 요청을 취소해 `tailscale serve`가 연결하던 것을 버린 경우)은 로그 없이 닫는다. Cloudflare의 공개 호스트 이름이 남아 있어도 그 주소는 502만 돌려준다. 고정 바인드 `<서버의 tailnet 주소>:8090`과 serve 구성은 서로 의존하므로 함께 확인하고 임의로 바꾸지 않는다. tailscaled를 root가 아닌 계정으로 돌리면 `tailscaledUID`도 바꿔야 한다.

| 환경변수 | 상태·역할 |
|---|---|
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 필수. Google 웹 애플리케이션 OAuth 클라이언트 자격 증명 |
| `GOOGLE_REDIRECT_URL` | 필수. 캘린더 동의의 redirect URI: 대시보드를 여는 tailnet 주소의 HTTPS·호스트·`/api/calendar/callback` 경로. 예: `https://<서버>.<tailnet>.ts.net/api/calendar/callback`. Gmail 연결(`/api/mail/gmail/callback`)과 디스코드 메시지의 대시보드 링크도 이 주소의 출처를 쓴다 |
| `DASHBOARD_TOKEN_KEY` | 필수. `openssl rand -base64 32`로 생성한 32바이트 키의 base64 값. 계정별 refresh token을 AES-256-GCM으로 암호화 |
| `DASHBOARD_TAILNET_LOGINS` | 필수. 대시보드를 쓸 수 있는 tailnet 로그인(쉼표 구분, 대소문자 무시. 예: `owner@example.com`). 기본값이 없고 비어 있으면 서버가 시작하지 않는다. 계정은 이 로그인과 이메일이 같은 `users` 행이며 없으면 첫 요청에 만든다 |
| `DASHBOARD_DB` | SQLite 파일 경로. 비어 있으면 작업 디렉터리의 `dashboard.db` |
| `DASHBOARD_STOCKS_EMAIL` | 선택. 요약 카드(`/api/stocks-summary`)를 볼 단 하나의 계정 이메일. 앞뒤 공백·대소문자를 무시하며 비우면 요약은 누구에게도 보이지 않는다(403, 링크만) |
| `DASHBOARD_STOCKS_URL` | 선택. 주식 서비스의 https origin(경로·쿼리 없이, 토큰이 가므로 `http`는 루프백 주소에만 허용). 비우면 `https://stocks.eno74.party`. 형식이 틀리면 서버가 시작하지 않는다 |
| `DASHBOARD_STOCKS_SUMMARY_TOKEN` | 선택. 주식 서비스의 `STOCKS_SUMMARY_TOKEN`과 같은 값(`openssl rand -base64 48`). 앞뒤 공백을 빼고 32자 이상이어야 요약 카드가 켜지고, 아니면 `/api/stocks-summary`는 503(변수 이름만 로그). 서버만 읽고 서비스로만 보낸다 |
| `DASHBOARD_STATUS_EMAIL` | 선택. 서버 상태(`/api/server-status*`)를 볼 단 하나의 계정 이메일. 앞뒤 공백·대소문자를 무시하며 비우면 아무도 보지 못한다(403). 프로세스 사용자·서비스 이름이 서버 내부를 드러내므로 소유자에게만 보인다 |
| `DASHBOARD_STATUS_UNITS` | 선택. 감시할 서비스, 쉼표 구분. 항목은 `[이름표=]유닛`(시스템 유닛, `systemctl show`), `[이름표=]user:유닛`(대시보드가 도는 계정의 사용자 유닛, `systemctl --user show`), `[이름표=]user:계정/유닛`(다른 계정의 사용자 유닛, 접미사가 없으면 `.service`), `[이름표=]podman:계정/컨테이너`(다른 계정의 rootless Podman 컨테이너), `[이름표=]proc:이름`(그 `comm` 이름의 프로세스가 도는지). `계정/` 항목은 그 계정에 상태 보고(`deploy/status-report`)를 설치해야 읽힌다('서버 상태' 절). 이름표가 없으면 유닛·컨테이너·프로세스 이름이 이름표다(계정이 달라도 이름이 같으면 이름표를 붙인다). 예: `web=web.service,user:tunnel,backup.timer,user:pods/notes,blog=podman:pods/blog,vault=proc:vault`. 형식이 틀린 항목은 몇 번째인지만 로그에 남기고 건너뛴다. 실제 목록은 저장소에 넣지 않고 서버 `server.env`에만 둔다 |
| `DASHBOARD_STATUS_CPU`, `DASHBOARD_STATUS_MEMORY`, `DASHBOARD_STATUS_DISK`, `DASHBOARD_STATUS_TEMPERATURE` | 선택. 판정 기준 `주의,문제`(퍼센트, 온도는 °C). 비우면 85,95(온도 80,90). `0 < 주의 ≤ 문제`가 아니면 변수 이름만 로그에 남기고 기본값을 쓴다 |
| `DASHBOARD_STATUS_PROCESS_GB` | 선택. 프로세스 하나의 상주 메모리(RSS)가 이 크기(GB, 1024³바이트)를 넘으면 문제. 비우면 8이고 소수도 된다. 0보다 큰 수가 아니면 변수 이름만 로그에 남기고 8을 쓴다. 메모리 한도로 묶은 프로세스는 한도에서 커널이 끝내므로 한도보다 낮게 잡는다 |
| `DASHBOARD_STATUS_ORCA_URLS` | 선택. Orca가 HTTP로 응답하는지 볼 주소(`http://호스트:포트`), 쉼표 구분. 하나라도 응답하면 정상이다. 비우면 검사하지 않고, 형식이 틀린 항목은 변수 이름과 순번만 로그에 남기고 건너뛴다 |
| `DISCORD_BOT_TOKEN`, `DISCORD_APP_ID`, `DISCORD_CHANNEL_ID` | 선택. 서버 상태 봇('디스코드 봇' 절): 봇 토큰, 애플리케이션 ID, 알림 채널. 셋 다 비우면 봇이 꺼진다(로그 `discord bot off: DISCORD_* settings are unset` 한 줄). 아래 공용 두 키까지 다섯 중 일부만 있거나 ID가 숫자가 아니어도 꺼지고 변수 이름만 로그에 남긴다. 토큰은 Discord API 요청 헤더와 gateway 인증으로만 보낸다. 예전의 `DISCORD_APP_PUBLIC_KEY`·`DISCORD_CONTEST_APP_PUBLIC_KEY`는 읽지 않는다 |
| `DISCORD_CONTEST_BOT_TOKEN`, `DISCORD_CONTEST_APP_ID`, `DISCORD_CONTEST_CHANNEL_ID` | 선택. 공모전 봇(별도 애플리케이션): 같은 뜻의 세 키. 셋 다 비우면 공모전 하네스 알림과 `/contest`가 Discord에 없다(서버 상태 봇이 대신하지 않는다. 로그 `discord contest bot off: DISCORD_CONTEST_* settings are unset` 한 줄). 일부만 있거나 형식이 틀리면 위와 같이 꺼진다 |
| `DISCORD_CONTEST_GATEWAY` | 선택. `1`이면 공모전 봇이 gateway 연결로 공모전 스레드에 쓴 소유자의 글도 읽어 그 공모전에 `answer`로 보낸다('공모전 스레드에 쓰기'). 명령 연동(`DASHBOARD_CONTEST_COMMAND_KEY`)이 켜져 있어야 하고, Developer Portal에서 MESSAGE CONTENT INTENT를 켜야 한다(꺼져 있으면 로그 `discord contest bot gateway: stopped: close 4014 …`와 함께 공모전 봇의 gateway가 멈춰 명령·버튼도 답하지 않는다). 그 밖의 값이나 비우면 글은 읽지 않고 명령·버튼만 받는다 |
| `DISCORD_GUILD_ID`, `DISCORD_OWNER_USER_ID` | 두 봇 공용: 명령을 등록할 서버(guild), 명령을 쓸 수 있는 사용자. 켜는 봇이 하나라도 있으면 넣는다 |
| `DASHBOARD_CONTEST_EXPORT_HOST`, `DASHBOARD_CONTEST_EXPORT_KEY`, `DASHBOARD_CONTEST_EXPORT_KNOWN_HOSTS` | 선택. 공모전 하네스('공모전 하네스' 절): VM의 주소(호스트 이름이나 IP, `-`로 시작하거나 `@`가 있으면 안 됨), `dashboard` 계정의 ssh 개인 키와 고정한 호스트 키 파일의 절대 경로(공백·`%`·`~`·따옴표 없이). 셋 다 비우면 꺼지고, 일부만 있거나 형식이 틀려도 꺼지며 변수 이름만 로그에 남긴다 |
| `DISCORD_API_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://discord.com/api/v10` |
| `DASHBOARD_WEB_DIR` | 정적 웹 빌드 경로. 비어 있으면 `web/dist` |
| `DORM_MEAL_BASE_URL` | 생활관 사이트 주소 재정의(테스트용). 비어 있으면 `https://housing.seoultech.ac.kr` |
| `ECOS_API_KEY` | 선택. 한국은행 ECOS Open API 인증키(ecos.bok.or.kr에서 무료 발급). 비우면 `/api/economy/indicators`는 503이다. 키는 요청 경로에 들어가므로 URL과 요청 오류를 로그에 남기지 않고 ECOS `RESULT.CODE`만 남긴다. 바꾸면 다음 요청에서 새 키로 다시 받는다 |
| `UPBIT_BASE_URL`, `ECOS_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://api.upbit.com`, `https://ecos.bok.or.kr` |
| `GITHUB_TOKEN` | 선택. GitHub 위젯(`/api/github/repos`)이 쓰는 토큰. 공개 저장소 읽기만 하므로 권한 없는 fine-grained 토큰이면 된다. 있으면 한 시간 5000회 한도로 5분 캐시, 비우면 토큰 없이 서버 주소당 한 시간 60회 한도로 1시간 캐시한다(저장소 하나에 요청 4회). 로그에 남기지 않는다 |
| `GITHUB_API_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://api.github.com` |
| `GOOGLE_SUGGEST_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://suggestqueries.google.com/complete/search` |
| `DEVEVENT_BASE_URL`, `DEVPOST_BASE_URL`, `DEVFOLIO_BASE_URL`, `UNSTOP_BASE_URL`, `MLH_BASE_URL`, `CONTESTKOREA_BASE_URL`, `LINKAREER_BASE_URL`, `THINKGOOD_BASE_URL`, `ALLCON_BASE_URL`, `WEVITY_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://raw.githubusercontent.com`(`/brave-people/Dev-Event/master/README.md`), `https://devpost.com`, `https://api.devfolio.co`, `https://unstop.com`, `https://www.mlh.com`, `https://www.contestkorea.com`, `https://api.linkareer.com`(GraphQL), `https://www.thinkcontest.com`, `https://www.all-con.co.kr`, `https://www.wevity.com` |
| `MICROSOFT_CLIENT_ID`, `MICROSOFT_CLIENT_SECRET`, `MICROSOFT_REDIRECT_URL` | 선택. Microsoft Entra 앱 등록(개인·조직 계정 모두) 자격 증명과 redirect URI(HTTPS, 경로 `/api/mail/microsoft/callback`, 예 `https://<서버>.<tailnet>.ts.net/api/mail/microsoft/callback`). 셋 중 하나라도 없거나 redirect가 틀리면 Microsoft 메일만 꺼지고(503) 변수 이름만 로그에 남긴다. refresh token은 `DASHBOARD_TOKEN_KEY`로 암호화 |
| `GOOGLE_GMAIL_BASE_URL`, `MICROSOFT_AUTH_BASE_URL`, `MICROSOFT_GRAPH_BASE_URL` | 테스트용 상위 주소 재정의. 기본값은 `https://gmail.googleapis.com/gmail/v1`, `https://login.microsoftonline.com`, `https://graph.microsoft.com` |

예전 주식 기능이 남긴 표(증권사 키 암호문 `stock_broker_links` 포함)는 DB와 백업에 그대로 있고 서버는 읽지 않는다. 지우는 절차는 [데이터 모델](data-model.md) '주식 표 정리'(소유자 승인 후 실행)다.

Google 인증 환경변수 4개나 `DASHBOARD_TAILNET_LOGINS`가 없거나 형식이 잘못되면 서버 시작을 중단하며 오류에는 변수 이름만 표시한다. 캘린더는 위젯의 'Google 캘린더 연결'(`GET /api/calendar/connect`)로 동의한다: Google Calendar 범위 `https://www.googleapis.com/auth/calendar.events`(일정 읽기·쓰기)만 요청하며, 동의하는 Google 계정은 tailnet 로그인과 달라도 된다. 콜백은 이 범위나 이전의 `calendar.events.readonly`를 받았을 때 refresh token을 저장한다. 예전 Google 로그인이 저장한 grant는 그대로 쓴다. 읽기 전용 동의로 저장된 계정은 조회는 되지만 쓰기에서 Google이 `insufficientPermissions`로 거절하며, 서버는 403을 반환하고 위젯은 다시 연결을 안내한다. 서버는 SQLite의 계정별 암호화 refresh token으로 access token을 발급받아 계정별 메모리에만 두고 `primary`를 조회·변경한다. refresh token이 없거나 복호화할 수 없거나 `invalid_grant`이면 해당 토큰 행을 삭제하고 403을 반환한다. 다른 상위 실패는 502이며 기존 토큰을 유지한다. 테스트용 주소 재정의는 `GOOGLE_AUTH_URL`(기본 `https://accounts.google.com/o/oauth2/v2/auth`), `GOOGLE_TOKEN_URL`(기본 `https://oauth2.googleapis.com/token`), `GOOGLE_USERINFO_URL`(기본 `https://openidconnect.googleapis.com/v1/userinfo`), `GOOGLE_CALENDAR_BASE_URL`(기본 `https://www.googleapis.com/calendar/v3`)이다.

앱 인증은 tailnet 신원이다. 로그인·세션·로그아웃이 없고, 요청마다 `Tailscale-User-Login`이 `DASHBOARD_TAILNET_LOGINS`에 있는지 본다. 헤더가 없거나(태그된 기기) 둘 이상이거나 목록에 없으면 정적 파일을 포함한 모든 경로가 403이고, 웹은 '접속 확인' 카드로 알린다. 계정은 그 로그인과 이메일이 같은(대소문자 무시) `users` 행이다: 예전 Google 로그인으로 만든 계정을 그대로 잇고, 없으면 첫 요청에 만든다(`google_sub`는 `tailscale:<로그인>`). `DASHBOARD_STOCKS_EMAIL`·`DASHBOARD_STATUS_EMAIL`의 소유자 확인도 이 이메일로 한다. OAuth 임시 쿠키(`__Host-dashboard_calendar_oauth`·`__Host-dashboard_gmail_oauth`·`__Host-dashboard_ms_oauth`)는 `Secure`·`HttpOnly`·`SameSite=Lax`·`Path=/`, Domain 없음, 10분이다. tailnet 신원은 쿠키와 달리 어느 사이트가 일으킨 요청에도 실리므로 다른 사이트의 요청은 서버가 걸러 낸다(`origin.go`): 쓰기 요청은 `Origin`이 `https://<Host>`와 같아야 하고 `Origin`이 없으면 `Sec-Fetch-Site: same-origin`이어야 하며(아니면 403), `/api/` 읽기는 브라우저가 다른 사이트에서 왔다고 표시했으면(`Sec-Fetch-Site`가 있고 `same-origin`·`none`이 아님) 주소 이동(`Sec-Fetch-Mode: navigate`: 링크, OAuth 제공자의 콜백 복귀)만 받는다. 그래서 다른 페이지가 API를 이미지·스크립트·fetch로 부를 수 없다. 상위 주소 재정의 환경변수(`GOOGLE_*_URL`, `DORM_MEAL_BASE_URL`)는 HTTPS(테스트용 loopback HTTP 포함)만 받고 아니면 기본값을 쓴다. 모든 응답에 `frame-ancestors 'none'` CSP, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy: same-origin`을 붙인다. 서버는 헤더 10초·요청 30초·응답 60초·유휴 120초 타임아웃을 둔다. 학식 상위 실패는 2분간 502로 기억하고 상위 요청은 한 번에 하나만 보낸다.

인터넷에 열린 주소는 없다. tailnet ACL이 서버의 443을 본인 기기에만 열어야 하고, 그 안에서도 허용 목록에 없는 tailnet 로그인은 403이다. 웹 클라이언트에 공통 비밀 키를 내장하지 않는다. 계정이 바뀌면 계정 캐시만 지우고 계정별·기기별 배치는 보존한다.

메일 비밀값 경계: Gmail은 캘린더 동의와 분리된 메일 전용 Google 동의(`https://www.googleapis.com/auth/gmail.readonly`)로 받은 refresh token을 Gmail 계정마다 `gmail_tokens`에 AES-256-GCM(AAD `gmail_tokens:<user_id>:<google_sub>`)으로 저장한다. 캘린더 동의는 Gmail 범위를 요청하지 않는다. Microsoft는 `Mail.Read`를 요청한다. 미리보기와 연 메일의 본문을 위해 본문을 읽을 수 있는 범위를 쓰므로, DB와 `DASHBOARD_TOKEN_KEY`가 함께 새면 연결된 메일함 전체를 읽을 수 있다(사용자 선택). 서버는 목록에는 본문을 미리보기 200자로만 줄여 응답하고, 본문 전체는 사용자가 연 메시지 하나만 응답하며 둘 다 저장·기록하지 않는다. Microsoft 토큰은 `microsoft_tokens`에 AES-256-GCM(AAD `microsoft_tokens:<user_id>`)으로 저장하고 Microsoft가 새 refresh token을 주면 바꿔 저장한다. 네이버·IMAP 앱 비밀번호는 서버에 저장하지 않는다. 브라우저가 IndexedDB `dashboard-mail`에 꺼낼 수 없는(`extractable: false`) AES-GCM 키로 암호화해 두고 `POST /api/mail/imap`·`POST /api/mail/imap/messages/{uid}` 본문으로만 보낸다. 이 방식은 저장소 파일 복사는 막지만 같은 출처에서 실행되는 스크립트(XSS·확장 프로그램)는 막지 못하므로 계정 비밀번호가 아닌 앱 비밀번호만 안내한다. 그래서 메일 HTML은 같은 출처의 문서에 직접 넣지 않고 스크립트가 돌지 않는 `sandbox` 틀에만 넣는다. 메일 요약(보낸 사람·제목·미리보기)은 계정 캐시이며 계정이 바뀌면 지운다. 연 메일의 본문은 메일 화면의 메모리에만 있고 화면을 떠나거나 계정이 바뀌면 사라진다.

요청 제한(`internal/ratelimit`, 1분 고정 창, 넘으면 `429`와 `Retry-After`, 프로세스 메모리에만 있어 재시작하면 초기화)은 서버가 바깥으로 연결을 여는 경로에만 둔다: IMAP(`/api/mail/imap*`) 30회, 메일 이미지 600회. 모든 요청이 `tailscale serve` 하나에서 오므로 이 창은 tailnet 전체가 같이 쓴다. 디스코드 interaction은 Discord 사용자마다 60회다. 서버 타임아웃은 헤더 읽기 10초, 요청 읽기 30초, 응답 쓰기 60초, 유휴 연결 120초다.

### 사용 한도

선택 기능이다. `DASHBOARD_QUOTA_EMAIL`(허용된 tailnet 로그인 하나), `DASHBOARD_QUOTA_HOST`(비공개 Serve 호스트 이름), `DASHBOARD_QUOTA_DEVICE`(승인된 한 기기의 tailnet IPv4·IPv6, 쉼표 구분), `DASHBOARD_QUOTA_SENDER_UID`(예약 송신자의 숫자 UID)가 필요하다. 서버 자체나 중계 기기는 허용하지 않는다. 기기 재등록·주소 변경 전에 비활성화하고 소유자와 443 접근 정책을 다시 확인한다. 기존 Serve 연결 확인과 신원 헤더 교체가 전제다. 공개 프록시를 연결하지 않는다.

예약 송신자는 Linux 추상 Unix 소켓 `@dashboard-quota/v1`에서 상대가 대시보드 UID임을 확인한 뒤 한 번에 정제한 한도 JSON 하나(4096바이트 이하)를 보내고 닫는다. 받는 쪽도 송신 UID를 확인한다. 웹 요청으로 수집하지 않고 서버 재시작 뒤 다음 전달까지 비어 있다. 한도는 일반 오프라인 캐시에서 제외한다. 위젯이나 집중 보기가 열려 있을 때만 30초마다 읽고, 화면에서 떠나거나 접근을 거부당하면 지운다. 집중 보기도 대시보드의 일부여서 다른 기능과 별도 계정 경계가 생기지 않는다.

## 7. 새 위젯 추가 절차 — 현재 구현 계약

1. `widgets/<type>`에 표시 컴포넌트를 둔다. 기존 캐시를 사용하면 source나 API를 추가하지 않는다. 제목·여백·스크롤은 대시보드의 `WidgetFrame`(공통 `Card` 뼈대)이 맡고, 위젯은 본문만 그린다. 미수집·빈 자료는 `CardState`로 표시한다.
2. `widgets/registry.ts`에 `{ type, title, component, minSize }`를 등록하고, `lib/layoutConfig.ts`의 `DASHBOARD_LAYOUT.slots`에 `{ widget: '<type>', w, h }`로 추가할 때의 크기를 적는다. 기본 배치에도 넣으려면 `at: { x, y, order }`(12열 위치와 8·4열에서 쌓는 순서)를 함께 적는다. 시계처럼 데이터 수집이 없는 위젯은 표시 파일, 등록, 자리 한 줄씩으로 추가한다.
3. 새 인스턴스에 UUID를 발급하고 `WidgetInstance`·화면 구간별 `GridItem`을 이 계정·기기의 배치 문서(`dashboard:layout:<accountId>`)의 보이는 페이지에 추가한다. 기기별 위젯 설정(달력 보기, 생활관)은 `instance.config`에 둔다. 시간표의 표시 학기·eclass 과목 연결은 계정별 `TimetableSettings`에 둔다. 위젯마다 자체 캐시 복사본을 만들지 않으며 데이터 대상(학기·생활관)이 다르면 캐시 키를 분리한다.
4. 새 데이터 연동이 필요한 경우에만 독립 source와 모델·캐시 키를 정의한다.
5. 권한·외부 조회 부작용·비밀값 경계와 미수집/오래된 캐시/연동 실패/렌더링 실패를 확인한다. [기능과 사용법](features.md) 기술 스택에 없는 의존성이 필요하면 추가 전에 묻는다.
6. 일반 버튼은 `.pill` 계열을 명시한다. 달력·식단 탭·시간표 블록처럼 독자 모양이 필요한 버튼은 클래스를 붙이지 않고 위젯 CSS에서 꾸민다. 끌기 동작은 `usePointerDrag`로 포인터 수명주기만 공유하고 재정렬·크기 조절 판단은 위젯에 둔다.
7. 구현 시 문서·스키마·타입을 함께 동기화한다. 웹 compile·test와 실제 UI를 확인하고, Go 변경은 gofmt·vet 및 존재하는 테스트를 `httptest`로 검증한다.

서버 인증, 외부 사이트 파서, OAuth 발급 절차, 위젯 시스템과 배포는 구현·운영 단계와 구분한다.

## 배포

Windows에서 `powershell -ExecutionPolicy Bypass -File scripts/deploy.ps1`을 실행한다(PowerShell 7이면 `pwsh -File`). 배포할 곳은 저장소에 두지 않고 커밋하지 않는 `scripts/deploy.env`(`scripts/deploy.env.example`을 복사) 또는 환경변수에서 읽는다: `DASHBOARD_DEPLOY_SSH_HOST`(`-SshHost`, `<계정>@<서버>`), `DASHBOARD_DEPLOY_DIR`(`-RemoteDir`), `DASHBOARD_DEPLOY_BINARY`(`-Binary`). 인자, 환경변수, 파일 순으로 앞서고, 하나라도 없으면 빠진 이름을 알려 주고 빌드 전에 멈춘다. 값은 서버의 `dashboard.service`와 맞춘다. `-Unit`은 `dashboard`, `-GoArch`는 `amd64`가 기본값이다.

1. `npm --prefix web run build`로 `web/dist`를 만든다.
2. `GOOS=linux CGO_ENABLED=0`으로 `cmd/server`를 빌드한다(SQLite 드라이버가 순수 Go라 교차 빌드된다).
3. `<RemoteDir>/<Binary>.new`, `<RemoteDir>/web/dist.new`로 올린 뒤 한 번의 ssh에서 교체하고 `sudo systemctl restart <Unit>`을 실행한다. 직전 웹 빌드는 `web/dist.old`에 남는다.

systemd 유닛은 `WorkingDirectory=<RemoteDir>`, `ExecStart=<RemoteDir>/<Binary>`이고 비밀값은 `EnvironmentFile=<RemoteDir>/server.env`로만 주입한다. 스크립트는 `server.env`와 `dashboard.db`를 건드리지 않는다.

## Vaultwarden

비밀번호 금고는 대시보드가 아니라 서버의 Vaultwarden이 맡고, 대시보드에는 링크 목록의 바로가기 하나만 둔다. 구성은 `scripts/vaultwarden-setup.sh` 하나로 만든다. PowerShell에는 `<` 리디렉션이 없으므로 스크립트를 `scp`로 서버 홈에 올린 뒤 `ssh -t <계정>@<서버> "sudo bash ~/vaultwarden-setup.sh"`로 실행하고, 끝나면 복사본을 지운다.

- 로그인 셸이 없는 전용 계정 `vaultwarden`의 rootless podman 컨테이너다. Quadlet 사용자 유닛 `vaultwarden.service`이고, linger를 켜서 재부팅 후 자동으로 시작한다. 이미지는 `podman-auto-update`가 갱신한다.
- `127.0.0.1:8222`에만 바인드하고, `tailscale serve`가 `https://<서버>.<tailnet>.ts.net:8443`(tailnet 전용)으로 연결한다. tailnet ACL이 8443을 본인 기기에만 열어야 한다는 전제는 '6절' 인증 결정과 같다.
- 데이터는 `<vaultwarden 계정의 홈>/data`(700)에 있다. Vaultwarden 백업은 아직 없다. 대시보드 DB는 서버가 하루 한 번 `backups/`에 5일치 보관한다.
- 가입은 첫 계정을 만든 뒤 `SIGNUPS=false`로 다시 실행해 닫았다. 초대·비밀번호 힌트·관리자 페이지(`ADMIN_TOKEN`)는 쓰지 않는다.

## Google 캘린더 연결 설정

1. Google Cloud 콘솔에서 **웹 애플리케이션** OAuth 클라이언트를 만든다. 승인된 redirect URI는 `https://<서버>.<tailnet>.ts.net/api/calendar/callback`이며 `GOOGLE_REDIRECT_URL`과 일치해야 한다. redirect는 소유자의 브라우저가 따라가므로 tailnet 안에서만 열리는 주소여도 된다.
2. 데이터 액세스 범위에 `https://www.googleapis.com/auth/calendar.events`를 설정한다. 앱이 테스트 상태이면 사용할 Google 계정을 테스트 사용자에 추가한다.
3. 서버의 `server.env`에 `GOOGLE_CLIENT_ID`·`GOOGLE_CLIENT_SECRET`·`GOOGLE_REDIRECT_URL`·`DASHBOARD_TOKEN_KEY`·`DASHBOARD_TAILNET_LOGINS`를 설정한다. 암호화 키는 `openssl rand -base64 32`로 생성하고 실제 값은 저장소·로그에 남기지 않는다.
4. 첫 업데이트 전에 `dashboard.db`를 백업한다. 계정 도입 전 자료는 DB에 남지만 어느 계정에도 자동 귀속되지 않으며 API에서 보이지 않는다. 이미 계정에 귀속된 자료는 변경하지 않는다.

OAuth 앱은 Google 심사 없이 '프로덕션'으로 게시한다. 민감한 범위(`calendar.events`)를 심사받지 않았으므로 동의 화면에 'Google에서 확인하지 않은 앱' 경고가 나오며 고급 → 계속으로 진행한다. 미심사 앱은 사용자 100명까지만 허용된다. '테스트' 상태에서 받은 refresh token은 7일 뒤 만료되므로 게시 후 각 계정이 위젯의 'Google 캘린더 연결'로 한 번 다시 동의한다. 비밀번호 변경·접근 해제·6개월 미사용으로 토큰이 폐기되면 캘린더는 403을 반환하며 같은 방법으로 다시 연결한다. `DASHBOARD_TOKEN_KEY`를 바꾸면 기존 토큰을 복호화할 수 없어 각 계정이 다시 연결해야 한다.

## 주식 서비스

주식 기능은 따로 도는 서비스(`Eno74/stocks`, `https://stocks.eno74.party`)가 맡는다(2026-11-30 운영 전환, 대시보드의 주식 코드는 #104에서 지웠다). 대시보드에는 링크와 요약 카드만 있다. 주식 위젯은 서비스의 요약 카드이고, `#/stocks`, `#/stocks/stock/<종목>`, `#/stocks/schedule`(옛 북마크 포함)은 같은 탭에서 서비스의 `#/`, `#/stock/<종목>`, `#/schedule`로 넘어간다(뒤로가기가 돌아오지 않게 기록을 바꾼다). 요약 카드의 종목을 누르면 그 종목 화면으로 간다. 서비스는 따로 로그인하며 링크로 여는 최상위 이동이라 서비스의 세션 쿠키가 실린다.

요약은 대시보드 **서버**가 받아 넘기고 브라우저는 서비스의 API를 부르지 않는다. 요약 카드는 `DASHBOARD_STOCKS_EMAIL` 계정에만 시세를 보여 주고(다른 계정은 링크만. 소유자 키로 받은 시세를 다른 계정에 보여 주면 증권사 Open API 약관의 제3자 제공이다), 서비스가 답하지 못하면 "주식 요약을 가져오지 못했습니다"와 링크만 남는다.

- 서비스 주소는 `DASHBOARD_STOCKS_URL`이고 비우면 `https://stocks.eno74.party`다. 대시보드가 주식을 직접 맡는 길은 없다: 되돌리려면 #104 PR을 되돌려 다시 배포한다.
- 요약 토큰 `DASHBOARD_STOCKS_SUMMARY_TOKEN`은 서비스의 `STOCKS_SUMMARY_TOKEN`과 같은 값이다. 빠졌거나 32자보다 짧으면 시작 때 `DASHBOARD_STOCKS_SUMMARY_TOKEN is unset or shorter…`가 찍히고 카드는 링크만 보인다.
- 확인: 소유자 계정으로 대시보드를 열어 요약 카드(시장 날씨, 종목·가격·등락률·등급, 출처와 기준 시각)의 종목·등락률이 서비스 화면과 같은지, 종목을 누르면 서비스의 그 종목 화면으로 가는지, 다른 계정에는 링크만 보이는지, `/api/stocks/watchlist`가 404인지 본다.
- 예전 운영 `server.env`에 남은 주식 키(`DASHBOARD_STOCKS_MEMBERS`, `TOSS_*`, `KIS_*`, `ALPHAVANTAGE_API_KEY`, `DART_API_KEY`, `DATA_GO_KR_API_KEY`, `FRED_API_KEY`)는 이제 읽지 않으므로 소유자가 지운다. `DASHBOARD_BROKER_KEY`는 `stock_broker_links` 표를 지운 뒤에 지운다(그 전에 지우면 남은 암호문은 열 수 없게 될 뿐 동작은 같다).

## 서버 상태

대시보드 서버가 자기가 도는 컴퓨터를 직접 읽는다(`internal/serverstatus`). ssh·sudo를 쓰지 않고 `dashboard` 계정 권한으로 읽을 수 있는 것만 읽는다.

- 수집: 시작할 때 기준값을 한 번 읽고 10초 뒤부터 1분마다 읽는다. CPU(`/proc/stat`, 직전 읽기와의 차이)·부하(`/proc/loadavg`)·메모리(`/proc/meminfo`)·켜진 시간(`/proc/uptime`)·디스크(`/proc/self/mounts`의 `/dev/` 실제 파일 시스템을 `statfs`)·네트워크(`/proc/net/dev`)·온도(`/sys/class/hwmon`)와 감시 서비스다. 감시 서비스는 시스템 유닛 전부를 `systemctl show --timestamp=unix` 한 번에, 사용자 유닛을 `systemctl --user show` 한 번에 읽고, 타이머가 있으면 타이머가 띄우는 서비스(`Triggers`)를 한 번 더 읽는다. 다른 계정의 항목(`user:계정/…`, `podman:계정/…`)은 계정마다 상태 보고에 한 번 묻는다(아래). `proc:` 항목이 있을 때만 `/proc/<pid>/status`의 이름을 훑는다. systemctl은 비밀값이 든 서버 환경을 물려받지 않게 최소 환경(`LC_ALL=C`, 사용자 유닛이면 `XDG_RUNTIME_DIR=/run/user/<uid>`)으로 5초 제한을 두고 실행한다. 프로세스 목록은 요청할 때만 읽는다.
- 그래픽카드(`gpu.go`): `/sys/class/drm/card*/device` 중 `gpu_busy_percent`가 있는 첫 카드를 읽을 때마다 찾는다(번호는 부팅마다 바뀔 수 있다). `gpu_busy_percent`는 순간값이라 1초마다 읽어 두었다가 CPU처럼 직전 읽기 뒤의 평균으로 보인다. 메모리는 전용 메모리(`mem_info_vram_*`)를 보이고, 넘쳐서 시스템 메모리에서 빌린 양(`mem_info_gtt_used`)은 메모리 사용량에 이미 들어 있으므로 더하지 않고 따로 적는다. 모델 이름은 PCI 장치·리비전 번호로 `/usr/share/libdrm/amdgpu.ids`에서 찾는다. 카드가 없거나 값을 하나도 못 읽으면 화면에서 칸과 그래프를 숨기며 `unavailable`에 적지 않는다. 사용률과 메모리는 판정·알림에 쓰지 않는다(일하는 카드가 100%인 것은 정상이고 전용 메모리는 넘쳐도 동작한다). 온도는 hwmon 온도로 이미 판정한다.
- 저장: 최신 읽기는 메모리에만 두고, 1분 샘플(CPU·메모리·가장 찬 디스크·그래픽카드 사용률과 전용 메모리)은 `server_samples`에 7일, 감시 서비스의 켜짐↔꺼짐 변화는 `server_unit_changes`에 90일(서비스마다 마지막 변화는 계속) 둔다([데이터 모델](data-model.md) 3절).
- 백업(`backup.go`): 서버가 매일 04:20에 공모전 VM으로 보내는 백업의 유닛(이름은 상수 `backupService`·`backupTimer`)을 감시 서비스와 따로 `systemctl show`로 1분마다 읽는다(`Result`, 시작·끝 시각, 타이머의 다음 시각). 유닛이 없는 컴퓨터에서는 칸을 숨긴다.
  - 저장: systemd는 재부팅하면 지난 실행을 잊으므로 마지막 성공과 마지막 실패의 끝 시각을 `server_backup` 한 행에 둔다. 둘 중 늦은 쪽이 결과이고, 실패해도 마지막 성공 시각은 남는다. VM의 성공 표시 파일을 공모전 자료 받기에 싣는 대신 이렇게 한 이유: VM의 내보내기 프로그램과 자료 형식을 바꾸지 않고, 공모전 연동이 꺼져 있어도 보인다. 대신 백업이 끝나고 다음 읽기 전에 재부팅되거나, 대시보드가 멈춘 동안 백업과 재부팅이 모두 지나가면 그 실행은 기록되지 않는다.
  - 재부팅 뒤 실행한 적이 없어도 systemd의 `Result`는 `success`이므로 끝 시각이 있을 때만 실행으로 친다.
  - 판정: 마지막 성공이 36시간을 넘으면 이유 `backup`(주의)이다. 꺼짐과 백업 실패는 공모전 VM이 Discord로 따로 알리므로 이 이유는 알림에서 빼고 화면과 `/status`에만 보인다. 같은 까닭으로 백업 유닛은 `DASHBOARD_STATUS_UNITS`에 넣지 않는다.
  - 백업 크기는 root만 읽을 수 있어 보이지 않는다.
- 판정: `judge.go`의 `Judge`가 한 곳에서 정한다. 기준은 `Thresholds`(`DASHBOARD_STATUS_CPU` 등, 6절), 이유는 `Reason` 목록이고 전체 판정은 가장 나쁜 이유다. 감시 서비스 꺼짐과 상태 보고 없음은 문제, 타이머의 마지막 실행 실패와 읽지 못한 서비스는 주의다.
- 멈춤의 징후(`freeze.go`): 한 계정이 메모리 한도에 걸려 멈추면 CPU와 전체 메모리는 기준 안에 있어 위 기준값으로는 보이지 않는다. 그래서 셋을 더 보며 모두 문제다.
  - 부하(이유 `load`): 1분 평균이 32를 넘은 채 10분 이어지면. 32 이하로 읽히면 처음부터 다시 센다. 못 읽은 때는 끊지도 시작하지도 않는다.
  - 프로세스 메모리(이유 `process`): 프로세스 하나의 `VmRSS`가 `DASHBOARD_STATUS_PROCESS_GB`(기본 8GB)를 넘으면. `comm` 이름, PID, 계정, 크기만 보이고 명령줄은 읽지 않는다. 이름은 프로세스가 스스로 정한 `comm`이라 Node 프로그램은 `MainThread`로 보일 수 있다.
  - Orca(이유 `orca`): `DASHBOARD_STATUS_ORCA_URLS`의 주소에 동시에 GET을 보내 5초 안에 어디서도 HTTP 응답이 없는 읽기가 3번 이어지면. 상태 코드는 보지 않는다(`/`는 404). 멈춘 프로세스도 커널이 TCP 연결은 받아 주므로 연결만으로는 정상으로 치지 않는다. 포트가 목록 밖으로 바뀌면 문제로 알리므로 목록에 더한다.
- 다른 계정의 사용자 유닛·컨테이너: 그 계정의 사용자 매니저와 Podman은 그 계정에게만 답하고, 대시보드는 sudo를 쓰지 않는다. 그래서 그 계정에서 상태 보고(`deploy/status-report/report.py`, 그 계정의 사용자 서비스 `dashboard-status-report.service`, Python 표준 라이브러리만)가 돌며 대시보드가 물을 때 답한다.
  - 통로: 추상 유닉스 소켓 `@dashboard-status/<계정>`. 대시보드가 1분마다 연결하면 상태 보고가 그때 `systemctl --user show`(올라와 있는 서비스·소켓·타이머·path 유닛의 `Id`·`LoadState`·`ActiveState`·`SubState`·`StateChangeTimestamp`·`Triggers`)와 `podman ps --all`(이름·상태·헬스·시작·종료 시각만. 환경변수·명령줄·이미지·라벨·마운트는 읽지 않는다)을 읽어 JSON 하나(`version: 1`, `units`, `containers`, 못 읽은 쪽은 `null`)를 보내고 닫는다. 파일 대신 소켓인 이유: 홈 디렉터리가 `750`이고 ACL 도구(`setfacl`)와 root가 없어 대시보드만 읽을 수 있는 파일 자리를 만들 수 없다. 추상 소켓은 파일 권한이 없는 대신 양쪽이 `SO_PEERCRED`로 상대 uid를 확인한다: 상태 보고는 설치 때 받은 읽는 계정(대시보드)에게만 답하고, 대시보드는 그 계정 uid가 연 소켓의 답만 쓴다. 다른 계정이 이름을 먼저 차지해도 엿보거나 꾸밀 수 없고 '보고 없음'이 될 뿐이다. 답은 그때 읽은 값이라 '오래된 보고'가 없다.
  - 판단: 상태 보고가 5초 안에 답하지 않으면(꺼짐, 다른 uid, 형식 오류) 그 계정의 감시 서비스는 꺼짐이 아니라 '확인 불가'(`up: null`)이고, 이유 `report`(문제, 이름은 계정)가 붙는다. 꺼짐으로 치지 않는 근거: 상태 보고만 죽었을 때 컨테이너는 대개 그대로 돌고 있어, 꺼짐으로 치면 컨테이너마다 거짓 꺼짐·다시 켜짐 알림과 `server_unit_changes` 기록이 생긴다. 대신 아무것도 감시되지 않는 상태라 문제로 두어, 판정 알림('🔴 서버 문제: pods 계정 상태 보고 없음, … 상태를 읽지 못함', 3번 연속 약 3분)으로 상태 보고가 죽은 것도 알린다. 계정의 사용자 매니저가 통째로 죽어도(컨테이너도 같이 꺼짐) 같은 알림이 간다. 상태 보고가 답했지만 한쪽(`units`·`containers`)이 `null`이면 그쪽 항목만 확인 불가다.
  - 해석: 사용자 유닛은 시스템 유닛과 같이 판단한다. 올라와 있지 않은 유닛은 `not-found`(꺼짐). 컨테이너는 `running`이고 헬스가 `unhealthy`가 아니면 켜짐이고, 상태는 `running (healthy)`·`exited`처럼 쓴다. 목록에 없는 컨테이너는 `not-found`(꺼짐). 처음 볼 때의 변화 시각은 컨테이너의 마지막 시작(꺼져 있으면 종료) 시각이다.
  - 설치: 그 계정으로 한 번 `deploy/status-report/install.sh <대시보드 계정>`(root 불필요, 다시 실행하면 갱신). 스크립트가 `~/.local/lib/dashboard-status-report/report.py`와 `~/.config/systemd/user/dashboard-status-report.service`를 두고 켜며, 한 번 읽어 본 결과(유닛·컨테이너 수)를 출력한다. 로그인 없이 돌려면 그 계정에 linger가 켜져 있어야 한다. 그다음 `DASHBOARD_STATUS_UNITS`에 `podman:계정/컨테이너`나 `user:계정/유닛`을 더하고 대시보드를 재시작한다. 계정이나 컨테이너가 늘어도 설정만 더한다(상태 보고는 계정의 모든 유닛·컨테이너를 답한다).
- 읽을 수 없는 것: 상태 보고가 없는 다른 계정의 사용자 유닛은 그 계정의 사용자 버스가 막혀 있어 `proc:`로 프로세스가 도는지만 본다(마지막 변화 시각은 대시보드가 처음 본 때부터). 온도는 hwmon이 내주는 센서만 있다. 한 부분을 못 읽으면 그 부분만 비우고 `unavailable`에 적으며 나머지는 그대로 보인다.
- 알림: 봇이 켜져 있으면(`DISCORD_*`, '디스코드 봇' 절) `collect`가 읽을 때마다 `alerts.go`가 감시 서비스의 꺼짐·다시 켜짐과 판정(감시 서비스 꺼짐과 멈춤의 징후를 뺀 이유들로 다시 낸 것: 둘은 따로 알리므로)의 정상→주의·문제, 주의→문제, 정상으로 돌아옴을 채널에 보낸다. 멈춤의 징후는 부하, Orca, 프로세스마다 따로 알리고 풀리면 한 번 알린다: 판정에 묶으면 이미 문제일 때 새 징후가 묻힌다. 부하와 Orca는 이유가 붙은 읽기에 바로(이미 10분, 3번을 기다렸다), 프로세스는 2번 연속 읽혀야 보낸다. 새 상태가 서비스는 2번(약 2분), 판정은 3번(약 3분) 연속 읽혀야 보내고, 나쁜 소식을 보낸 항목은 30분 동안 같은 수준의 나쁜 소식을 다시 보내지 않는다(더 나빠지면 보낸다). 정상으로 돌아옴은 나쁜 소식을 보낸 항목에만 한 번 간다. 서비스를 읽지 못한 읽기는 세지 않는다. 알림 상태는 메모리에만 있고 모든 항목이 '정상이라고 말한 상태'에서 시작하므로, 재시작 직후에는 켜짐·정상 알림이 없고 그때 꺼져 있는 서비스만 2분 뒤 한 번 알린다. 보내지 못한 알림은 다음 읽기에 다시 보낸다. 메시지는 한두 줄: 무엇이, 지금 값(서비스 상태, 수치와 기준), 서울 시각, `#/server` 링크(로그인 redirect URL의 origin)다.
- 공모전 VM: 공모전 하네스가 도는 VM(Ubuntu)은 서버 밖이라 직접 읽지 않는다. 공모전 하네스 받기('공모전 하네스' 절, 5분마다 ssh 한 번)의 자료에 VM의 내보내기 프로그램이 읽은 `host`(켜진 시간, `/proc/stat` 누적 CPU 시간·코어 수·부하, `/proc/meminfo`, 루트 파일 시스템 statfs, `podman ps`의 하네스 컨테이너 상태·헬스·시작 시각)가 실려 오고, 하네스가 답하지 못한 오류 자료에도 실려 오므로 하네스가 죽어도 VM은 보인다. 새 포트나 ssh 키는 없다. `host`는 나머지 자료처럼 엄격히 검사하지만 따로 버린다: `host`가 틀리면 로그 `contest harness host: invalid:host.<부분>`만 남기고 공모전 자료는 그대로 받으며, 공모전 자료가 틀려도 `host`는 받는다. 마지막 `host`는 `harness_host`에 둔다([데이터 모델](data-model.md) 3절). CPU 사용률은 앞 `host`와의 누적 시간 차이(약 5분 평균)이고, 앞 것이 15분보다 오래됐거나 재부팅으로 줄었으면 비운다. 판정(`vm.go`)은 VM만의 것이고 서버 판정·알림·`/status`에 들어가지 않는다: 마지막 수신이 15분을 넘으면 '응답 없음'과 주의, 1시간을 넘거나 받은 적이 없으면 문제(이유 `stale`, 값은 분), 컨테이너가 `running`이 아니거나 `unhealthy`면 문제, 컨테이너 상태를 읽지 못했으면 주의, CPU·메모리·디스크는 서버와 같은 기준값. 서버 상태 화면의 '공모전 VM' 카드가 1분마다 `GET /api/server-status/vm`을 읽어 보인다.
- 화면: 서버 상태 화면(`#/server`)은 대시보드 서버 탭과 oracle 탭으로 나뉜다. 서버 탭은 이 절의 서버 상태 전부, oracle 탭(`web/src/serverstatus/VmBoard.tsx`)은 공모전 VM의 판정·온라인 여부·마지막 수신과 받기(실패 코드), CPU(코어·부하), 메모리·스왑, 루트 디스크(남은 공간), 하네스 컨테이너(상태·시작 시각·켜진 시간), 지난 24시간 그래프다. 그래프를 위해 받은 VM 상태를 받기마다 `harness_host_samples`에 7일 둔다. 두 탭 이름 옆 점은 각 판정이다(서버는 캐시된 최신 상태, oracle은 1분마다 받는 `GET /api/server-status/vm`).
- 확인: 배포 뒤 `systemctl is-active dashboard`, 서버 로그에 `server status units:`가 없는지, 소유자 계정으로 `#/server`를 열어 감시 서비스가 모두 켜짐이고 '상태 보고'가 모두 '받음'인지, `#/server/oracle`에서 공모전 VM이 온라인인지 본다. 로그인 없이 `/api/server-status`는 401이다. 상태 보고는 그 계정에서 `systemctl --user status dashboard-status-report`로 본다.

## 공모전 하네스

공모전 하네스(Autocontest-Harness)는 대시보드 서버가 아닌 VM에서 돈다(`Eno74/harness`의 `docs/contest-harness.md`). 대시보드는 보고를 받지 않고 직접 읽는다(`internal/hackathons/harness*.go`): 5분마다 `dashboard` 계정으로 ssh를 한 번 열면 VM의 `contest-export` 계정에 걸린 강제 명령이 JSON 하나를 출력하고 끝난다. 그 키로는 이 명령 하나만 실행되고, VM 쪽 계정·명령·키 등록은 `Eno74/harness`의 '대시보드 내보내기'가 맡는다.

- 명령: `/usr/bin/ssh -F none -i <키> -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=<고정한 known_hosts> -o GlobalKnownHostsFile=/dev/null -o IdentitiesOnly=yes -o IdentityAgent=none … -T -- contest-export@<호스트>`. `ssh`를 `PATH`에서 찾지 않고 절대 경로로 실행한다. 설정 파일·에이전트·포워딩 없이, 고정한 호스트 키가 아니면 접속하지 않는다. 원격 명령은 보내지 않는다. 최소 환경(`PATH`, `LC_ALL=C`, `HOME`)으로 실행해 서버 환경의 비밀값을 넘기지 않는다. 60초 안에 끝나지 않거나 1MB를 넘게 출력하면 프로세스 그룹째 끝낸다. 표준 오류는 버린다. 받기는 5분마다 하고, 공모전 봇 패널의 새로고침이 하나를 앞당길 수 있다(앞 받기를 시작한 지 1분이 지났을 때만).
- 자료(version 1): `{"version":1,"generated_at":RFC3339,"counts":{상태:수},"entries":[{id,title,organizer,url,deadline,state,type,level,priority,questions,reasons,latest_score,updated_at}],"attention":[{id,code,next}],"host":{…}}`, 실패하면 종료 코드 1과 `{"version":1,"error":"<코드>","host":{…}}`(겹친 호출은 `busy`), ssh 자체가 실패하면 빈 출력과 255. `attention.code`는 막힘 코드를 `, `로 이은 것(없으면 `none`), `next`는 다음 조치 코드(`user_submit_approval` 등)다. `host`는 없어도 되고, 있으면 `{"uptime":초,"cpu":{"cores","total","idle","load":[3]},"memory":{"total","available","swap_total","swap_free"},"disk":{"total","free","available"},"container":{"state","health","started_at":유닉스 초|null}}`이며 각 부분은 `null`일 수 있다('서버 상태' 절의 '공모전 VM'). 바이트·jiffies는 0 이상 정수, `idle ≤ total`, `available ≤ total`, 디스크 `available ≤ free ≤ total`, 코어 1~4096, `state`는 `[a-z][a-z-]` 32자, `health`는 `[a-z]` 32자까지.
- 검사: 자료는 남의 공고를 읽는 에이전트가 쓸 수 있으므로 믿지 않는다. 알 수 없는 필드·빠진 필드·뒤에 남는 데이터·잘못된 UTF-8이 있거나 한 필드라도 규칙을 어기면 자료 전체를 버린다(고치지 않는다). 규칙: `id`는 `[a-z0-9-]+` 128자 이하이고 겹치지 않음, `url`은 `''` 또는 공백·제어 문자·양방향 재정렬 문자가 없는 `http(s)` 주소(2000바이트, 사용자 정보 없음. 디스코드에는 그중 공백·큰따옴표·`<>`·백슬래시·`^`·백틱·중괄호·`|`가 없는 ASCII 주소만 `<…>`로 넣는다), `title` 300자·`organizer` 200자(제어 문자·줄 바꿈·양방향 재정렬 문자 없음), `state`는 `[a-z_]` 40자, `deadline`·`updated_at`은 날짜(+시각·오프셋), `generated_at`은 RFC 3339, `level` 0~9 정수, `priority` ±10억, 질문·이유 각 20개·1000자, 점수 ±100만, 막힘 코드 `[a-z0-9_:]` 64자 16개까지, 다음 조치 `[a-z0-9_.-]` 64자, 항목 5000개. 어떤 값도 셸 명령에 들어가지 않고 SQL은 매개변수로만 쓴다.
- 저장: 검사를 통과한 자료만 `harness_export.snapshot`에 두고, 공모전마다 지금 상태와 그 상태를 처음 본 시각을 `harness_states`에 둔다([데이터 모델](data-model.md) 3절). 받기가 실패하면 마지막 정상 자료를 그대로 두고 실패 코드를 적는다. 코드: `ssh_failed`(종료 255: 연결·키·호스트 키), `remote:<코드>`(하네스의 오류, 예 `remote:busy`), `timeout`, `too_large`, `exit_status`, `unavailable`(ssh를 실행하지 못함), `not_json`, `bad_version`, `invalid_utf8`, `invalid:<필드>`(예 `invalid:entries[3].url`). 로그에는 `contest harness pull: <코드>`만 남는다. 한 번의 실패(예 `busy`)는 다음 5분 받기에서 저절로 풀린다.
- 화면: 공모전 화면의 진행(`#/hackathons/progress`: 배정·진행·계획 검수·제출 승인 대기, 마감 순, 레벨·우선순위·최근 점수·다음 조치. 그 아래 '게이트 통과 (N)' 칸에 게이트 통과 공모전 전부와 자동 시작 스위치, '공모전 명령' 절)과 확인 필요(`#/hackathons/attention`: 제출 승인·계획 검수·보류 질문과 막힘 코드) 탭. 받은 시각과 지난 시간, 마지막 받기 실패 코드와 시작 시각, 상태별 수를 보인다. 모든 글은 텍스트로만 그리고 링크는 `http(s)`만 `rel="noopener noreferrer"`로 연다. 로그인한 모든 계정이 같은 자료를 본다.
- 알림: 공모전 봇('디스코드 봇' 절)이 켜져 있으면 받기마다 앞 자료와 비교해 바뀐 것을 한 메시지로 보낸다(5분에 많아야 하나, 바뀐 것이 없으면 없음): 새로 게이트 통과(제목·마감·레벨·우선순위), 새로 보류(질문 3개까지), 계획 검수 대기, 제출 승인 대기(점수), 새 막힘 코드(다음 조치), 1시간 넘게 이어진 받기 실패(한 번)와 그 뒤 회복(한 번). 연동을 켠 뒤 첫 자료는 기준으로만 두고 알리지 않으며, 봇을 나중에 켜도 저장된 자료부터 비교한다. 보내지 못한 줄은 다음 메시지에 붙는다(메모리, 50줄). 메시지 안의 하네스 글은 공백을 한 칸으로 줄이고 Discord 마크다운 문자를 모두 escape해 굵게·링크·멘션·코드 블록이 되지 않는다. 채널은 `DISCORD_CONTEST_CHANNEL_ID`다. 공모전 봇이 꺼져 있으면 알리지 않는다(서버 상태 봇으로 보내지 않는다).
- 주간 공모전 알림(`internal/hackathons/harness_weekly.go`): 하네스는 일주일에 한 번 맞는 공모전을 찾고, 자료의 선택 필드 `weekly`에 마지막 회차를 싣는다: `{"id":"<yyyymmdd>-<hhmmss>","at":RFC3339,"result":"found|none|skipped_usage|failed","contests":[{id,title,url,deadline,build,prize,checks}]}`(글은 300자, `checks`는 8개까지, `contests`는 `found`일 때만 있고 20개까지 받는다). 없으면 회차가 없는 것이고, 있는데 모양이 틀리면 다른 필드처럼 자료 전체를 버린다(`invalid:weekly.<부분>`). 저장하는 자료와 `GET /api/contest-harness`에는 넣지 않는다. 공모전 봇이 켜져 있으면 회차마다 채널에 메시지 하나를 한 번만 보낸다: 앞의 세 개까지 이름, 마감, 만드는 것, 상, 확인할 점, 공식 링크. 만드는 것(45자)·상(35자)·확인할 점은 각각 짧은 한 줄이고 자세한 것은 공식 링크로 본다. 길면 괄호 안을 빼고, 그래도 길면 쉼표 같은 경계까지의 앞부분만 쓰며, 말 중간에서 자르지 않는다(줄일 수 없으면 "공식 링크에서 확인"). 확인할 점은 25자 이하인 것만 그대로 쓰고 나머지는 "그 밖에 n가지는 공식 링크에서 확인"으로 센다. `none`이면 "이번 주는 없음", `skipped_usage`면 사용률 70% 이상이라 건너뛰었다고, `failed`면 실패했다고 한 줄이다. 보낸 회차의 `id`를 `harness_weekly`에 두므로 서버가 재시작하거나 자료를 다시 받아도 다시 보내지 않고, 보내지 못했으면 적지 않고 다음 받기에서 다시 보낸다. 회차 `id`를 Discord의 `nonce`(`enforce_nonce`)로 써서, 메시지는 갔는데 답을 받지 못한 경우의 중복도 몇 분 안에서는 막는다. 메시지가 1900자를 넘으면 설명 줄을 모두 "공식 링크에서 확인"으로 바꾼다.
- 동결 중(`new_work_frozen`이 `true`)에는 판정만 된 공모전(게이트 통과, 질문이 있는 보류)의 스레드를 새로 열지 않는다. 시작할 수 없고, 채널에는 주간 알림 하나만 간다. 보류와 질문은 확인 필요 탭에서 본다. 이미 있는 스레드, 진행 중·계획 검수·제출 승인 대기, 막힘 코드, 받기 실패 알림은 그대로다. 동결을 풀어도 그동안 열지 않은 스레드를 한꺼번에 열지 않는다: 그 뒤에 상태나 질문이 바뀐 공모전만 연다.
- `/contest`: 소유자만, 답은 채널에 보통 메시지로 간다(본인에게만 보이는 답이 아니다). 인자가 없으면 게이트 통과·진행 중 공모전을 마감 순으로 10개, `id`를 주면 그 공모전의 상태·마감·점수·공고 링크·질문·이유·막힘 코드. 답은 1800자 안에서 만든다: 머리글과 `자세히:` 링크, (`id`를 주면) 그 공모전의 막힘 코드 줄이 먼저 자리를 잡고 나머지 줄은 남은 자리에 넣는다. 들어가지 않는 줄은 자르지 않고 빼며 "외 n개"·"외 n건"으로 센다. 보기만 한다. 승인·제출 명령은 없다.
- 패널: 공모전 봇이 켜져 있으면 알림 채널에 패널 메시지 하나를 두고 받기마다 고쳐 쓴다('디스코드 봇' 절의 '공모전 봇 패널').

### 켜기 (소유자)

서버에서 한다. 아래 `<홈>`은 `dashboard` 계정의 홈 디렉터리(절대 경로)다. 호스트 주소와 키는 `server.env`와 `dashboard` 계정 홈에만 둔다. 저장소·채팅·로그에 붙여 넣지 않는다.

1. 키(이미 있으면 건너뛴다): `sudo -u dashboard ssh-keygen -t ed25519 -N '' -C dashboard-contest-export -f <홈>/.ssh/contest-export`. 공개 키 `<홈>/.ssh/contest-export.pub` 한 줄을 VM에 넣는 것은 `Eno74/harness`의 절차(`setup.sh --export-key`)다. 개인 키는 `dashboard` 계정 밖으로 옮기지 않는다.
2. 호스트 키 고정: VM에서 `ssh <VM> cat /etc/ssh/ssh_host_ed25519_key.pub`로 공개 키를 받아, 앞에 `DASHBOARD_CONTEST_EXPORT_HOST`와 똑같은 호스트 이름(또는 주소)을 붙인 한 줄(`<호스트> ssh-ed25519 AAAA…`)을 `<홈>/.ssh/contest-export.known_hosts`에 쓴다(`dashboard` 소유, 600). `ssh-keyscan`으로 받았다면 `ssh-keygen -lf`의 지문이 VM에서 본 것과 같을 때만 쓴다.
3. 손으로 한 번: `sudo -u dashboard ssh -F none -i <홈>/.ssh/contest-export -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=<홈>/.ssh/contest-export.known_hosts contest-export@<호스트> | head -c 100` → `{"version":1,"generated_at":…`.
4. `server.env`: `DASHBOARD_CONTEST_EXPORT_HOST=<호스트>`, `DASHBOARD_CONTEST_EXPORT_KEY=<홈>/.ssh/contest-export`, `DASHBOARD_CONTEST_EXPORT_KNOWN_HOSTS=<홈>/.ssh/contest-export.known_hosts`. 디스코드 알림과 `/contest`를 쓰려면 공모전 봇도 켠다('디스코드 봇' 절의 '공모전 봇 켜기').
5. `sudo systemctl restart dashboard`. 로그(`journalctl -u dashboard`)에 `contest harness off:`가 없어야 하고, `contest harness pull: <코드>`가 이어지면 위 코드를 본다. `#/hackathons/progress`에 받은 시각이 보이고, 공모전 봇이 켜져 있으면 알림 채널에 패널이 생기고 디스코드에서 `/contest`가 목록을 답한다(봇이 명령을 다시 등록하므로 재시작 뒤 바로 보인다). 첫 자료는 알리지 않으므로 알림은 다음 변화부터 온다.

끄려면 세 키를 비우고 재시작한다. 화면에는 "연동이 꺼져 있음"과 마지막으로 받은 자료가 남는다. 키를 없애려면 VM 쪽에서 `setup.sh --no-export-key`(`Eno74/harness`)를 하고 `dashboard`의 두 파일을 지운다.

## 디스코드 봇

디스코드 봇은 둘이고, Developer Portal에서 따로 만든 애플리케이션이라 이름·아이콘·토큰이 다르다. 서버 상태 봇은 서버 상태 알림과 `/status`, 공모전 봇은 공모전 하네스 알림·`/contest`·패널을 맡는다. 둘 다 대시보드 서버 안에서 처리한다(`internal/discord`). 따로 프로세스가 없다. 알림과 패널은 Discord REST API(`POST /channels/{채널}/messages`, 패널 고치기는 `PATCH /channels/{채널}/messages/{메시지}`, 그 봇의 토큰)로 보낸다. 대시보드는 tailnet 안에서만 열리므로 Discord가 서버를 부를 수 없고 Interactions Endpoint URL을 쓰지 않는다. 대신 봇마다 Discord gateway에 웹소켓으로 연결해(서버에서 나가는 연결) 명령과 버튼을 `INTERACTION_CREATE`로 받고, 답은 REST `POST /interactions/{id}/{token}/callback`으로 보낸다. interaction은 intent 없이 온다(공모전 봇은 `DISCORD_CONTEST_GATEWAY=1`일 때만 글을 읽는 intent를 더한다, '공모전 스레드에 쓰기'). 애플리케이션에 Interactions Endpoint URL이 남아 있으면 Discord가 gateway 대신 그 주소로 보내므로, 서버는 시작할 때 봇마다 `PATCH /applications/@me`로 그 값을 비운다(실패하면 로그 `… gateway: Interactions Endpoint URL not removed (…)`가 남고, 그때는 Developer Portal에서 직접 지운다). Discord 사용자마다 1분에 60번까지 답하고 한 봇이 동시에 답하는 것은 8개까지다. 넘는 것과 답하지 않는 형식(모르는 버튼, 패널이 없는 봇의 버튼 등)은 답 없이 둬서 Discord가 응답 없음으로 보이며 로그에는 상태 코드만 남는다. 메시지·패널·답에는 누구도 멘션되지 않게(`allowed_mentions`) 보낸다. 서버 상태 봇의 `/status` 답은 명령을 쓴 사람에게만 보이고(ephemeral), 공모전 봇은 본인에게만 보이는 답 없이 `/contest` 답을 채널 메시지로 보내고 버튼은 패널을 그 자리에서 다시 그린다. 소유자가 아닌 사람에게 가는 거절만 본인에게만 보인다.

- 답: 명령에는 메시지(type 4)로 답한다. 공모전 명령 버튼은 nonce와 스레드를 확인하고 입력이 필요하면 모달(type 9)을 열며, VM 호출 전에 지연 응답(type 6)을 보낸다. 보기 버튼(`panel:progress`·`panel:attention`·`panel:soon`·`panel:passed`·`panel:refresh`)은 누른 메시지를 그 보기로 다시 그린다(type 7 UPDATE_MESSAGE, 새 메시지 없음).
- 켜고 끄기: 두 봇은 따로 켜진다. 각 봇은 자기 키 셋(서버 상태 `DISCORD_BOT_TOKEN`·`DISCORD_APP_ID`·`DISCORD_CHANNEL_ID`, 공모전 `DISCORD_CONTEST_BOT_TOKEN`·`DISCORD_CONTEST_APP_ID`·`DISCORD_CONTEST_CHANNEL_ID`)과 공용 `DISCORD_GUILD_ID`·`DISCORD_OWNER_USER_ID`가 모두 맞아야 켜진다. 공모전 봇이 꺼져 있으면 공모전 하네스 알림과 `/contest`는 Discord에 없고, 서버 시작 때 `discord contest bot off: …`가 한 줄 남는다. 서버 상태 봇이 대신 보내거나 답하지 않는다.
- 명령 등록: 서버가 시작할 때마다 봇마다 `PUT /applications/{앱}/guilds/{서버}/commands`로 자기 명령만 덮어쓴다(서버 상태 봇 `/status`, 공모전 봇 `/contest`와 선택 문자열 인자 `id`). 같은 내용을 덮어쓰는 것이라 여러 번 해도 같고, guild 명령이라 바로 보인다. 예전에 서버 상태 봇에 있던 `/contest`는 이 덮어쓰기로 사라진다. 실패하면 `discord commands: discord PUT: status <코드>`(공모전 봇은 `discord contest commands: …`)만 로그에 남고 알림은 그대로 동작한다.
- 권한: 두 명령과 패널 버튼 모두 `DISCORD_OWNER_USER_ID` 사용자에게만 답한다. 다른 사용자는 명령에 "이 명령은 서버 소유자만 쓸 수 있습니다.", 버튼에 "권한 없음: 서버 소유자만 누를 수 있습니다."를 본인에게만 받는다. 봇은 자기 명령에만 답하고 다른 명령에는 "모르는 명령입니다."다. `/contest`는 조회 명령이며, 공모전 하네스가 꺼져 있으면 그렇다고 답한다('공모전 하네스' 절).
- 채널: 서버 상태 알림은 `DISCORD_CHANNEL_ID`, 공모전 하네스 알림과 패널은 `DISCORD_CONTEST_CHANNEL_ID`. 같은 채널이어도 되며, 그 채널에서 각 봇에게 보기·보내기를 허용한다. 공모전 봇은 패널이 embed라 링크 첨부(`Embed Links`)도 있어야 한다. 패널을 고정하려면 그 채널에서 공모전 봇에게 메시지 고정(`Pin Messages`)을 더 허용한다(없으면 고정하지 않고 동작한다).
- 로그: 토큰·interaction 본문·Discord 응답은 남기지 않는다. 보내기 실패는 `server status alert: discord POST: status <코드>`·`contest harness alert: …`(또는 `unreachable`)다. 패널을 올리거나 고치지 못하면 `discord contest bot panel: discord POST: status <코드>`(고치기는 `PATCH`), 고정이 권한 부족(403) 말고 다른 이유로 실패하면 `discord contest bot panel pin: …`다.

### 공모전 명령

`DASHBOARD_CONTEST_COMMAND_KEY`를 설정하면 내보내기와 같은 호스트·known_hosts에서 별도 계정 `contest-command`의 강제 명령을 사용한다. 한 SSH 연결에 최대 16 KiB의 JSON 요청을 표준 입력으로 보내며 제한 시간은 90초다. 대시보드의 `POST /api/contest-harness/commands`는 계정과 origin 검사를 거쳐 `DASHBOARD_STATUS_EMAIL` 소유자만 사용할 수 있다. 진행 탭과 디스코드 패널의 **게이트 돌리기**는 두 진입점 합계 10분에 한 번이며 VM에서 사용량에 따라 `capacity`를 반환할 수 있다. 진행 중인 공모전은 **중지**, 전체는 **전부 정지**로 정지한다. **동결 해제**는 소유자가 한 번 더 확인한다. 동결 상태는 내보내기의 `new_work_frozen`, 없으면 마지막으로 성공한 전체 정지·해제 결과에서 읽는다.

진행 탭 아래 **게이트 통과 (N)** 칸은 게이트 통과(`gate_pass`) 공모전을 마감 순으로 한 줄씩(제목 링크, 주최, 마감과 D-day, 유형, 레벨·우선순위, 접힌 통과 이유) 보인다. 소유자는 줄마다 **진행**·**보류**(기본)·**건너뛰기** 중 하나를 고른다. 진행과 보류는 `contest_approvals`에 둔다(공모전 id 기준, 게이트 통과가 아니게 되면 지운다). 건너뛰기는 확인을 받은 뒤 고정 사유 "사용자: 진행 탭에서 건너뜀"으로 `skip` 명령을 바로 보낸다. 레벨마다 마감까지 남아야 하는 날(L1 2일, L2 5일, L3 10일, L4 14일, L5 30일, 그 밖의 레벨과 레벨 없음 30일)보다 마감이 가까우면(마감 날짜를 읽지 못해도) **마감 빠듯**으로 표시한다.

**자동 시작** 스위치(기본 꺼짐, `contest_autostart`)는 진행 탭과 공모전 봇 패널에 있다. 켜져 있으면 받기가 성공할 때마다, 배정됨·진행 중 공모전이 없고 새 작업 동결이 해제로 확인되어 있으면(확인 전이면 기다린다) 진행으로 고른 게이트 통과 공모전 중 마감 빠듯이 아닌 것에서 마감이 가장 가까운 하나(마감 없음은 마지막, 같으면 우선순위가 높은 것)에 `launch`를 보낸다(`by`는 `dashboard:auto-start`). 한 번에 하나다: 하네스가 받아들인 공모전이 시작 전부터 게이트 통과로 남아 있으면 다음 받기까지 기다리고, 30분이 지나도 그대로면 `not_started`로 멈춘다. 결과가 `capacity`·`busy`이면 모든 시작을 15분 쉬고, 연속될 때마다 쉬는 시간을 두 배로(최대 2시간) 늘린다. `wrong_state`이면 그 공모전만 1시간 건너뛰고 다른 공모전은 계속 보며, 같은 공모전이 연속 세 번 `wrong_state`이면 진행 선택을 보류로 되돌리고 채널에 한 줄 알린다. 이 대기 상태는 메모리에만 두며 재시작이나 소유자가 스위치를 바꾸면 지워진다. `contest_autostart`에 시작 기록이나 멈춤을 쓰지 못하면 메모리에서 꺼진 것으로 두고, 다음 받기들에서 그 쓰기가 성공할 때까지 시작하지 않는다. 그 밖의 오류면 자동 시작을 끄고 코드를 진행 탭과 패널에 보이며 공모전 봇 채널에 한 번 알린다. 받아들인 시작도 채널에 한 줄 알린다. 꺼져 있으면 진행으로 고른 줄마다 **시작** 버튼이 있고, 마감 빠듯이면 한 번 더 확인한다.

확인 필요 탭과 공모전별 디스코드 스레드에서 상태에 맞는 행동을 고른다. 계획·제출 승인에는 소유자가 쓴 사유가 필요하고, 제출 승인에는 화면에 표시했던 요청 토큰도 일치해야 한다. 봇은 소유자 검사를 거쳐 버튼·모달을 처리하고, `DISCORD_CONTEST_GATEWAY=1`이면 스레드에 쓴 소유자의 글도 `answer`로 보낸다(아래 '공모전 스레드에 쓰기'). 처리 결과와 소유자의 글은 스레드 메시지로 남기며 멘션을 끈다. 성공 후 최근 자료를 다시 받는다.

**스레드 닫기**: 받기에서 스레드가 있는 공모전이 `skipped`·`rejected`·`duplicate`·`closed`로 바뀌면 그 스레드에 "이 공모전은 안 하기로 해서 스레드를 닫아요 (상태: …)" 한 줄을 쓰고, `contest_threads` 행을 닫는 중(`nonce`가 `closing`)으로 표시한 뒤 스레드를 보관하고 잠근다(`PATCH /channels/{스레드}`의 `archived`·`locked`). 보관이 되면(또는 스레드가 없으면 404) 행을 지운다. `submitted`는 "제출을 마쳐서 스레드를 보관해요 (상태: submitted)"를 쓰고 보관만 한다(잠그지 않는다). 닫는 중부터는 그 스레드에 알림을 보내지 않고, 거기 쓴 글도 읽지 않으며, 예전 버튼은 "최신 알림의 버튼을 사용해 주세요."가 된다. 같은 공모전이 다시 게이트를 통과하는 등 스레드 알림이 생기면 새 스레드를 연다. 한 줄 쓰기가 실패하면(스레드가 없어진 404와 이미 보관된 경우는 빼고) 다음 받기에서 다시 하고, 보관이 실패하면 한 줄은 다시 쓰지 않고 보관만 다음 받기에서 다시 한다(대시보드가 재시작하면 닫는 중인 스레드는 그대로 남는다). 보관·잠금은 공모전 봇에게 `Manage Threads`가 있어야 하며, 없어서 403이면 행을 지우고 로그 `contest thread close: no Manage Threads permission; threads stay open`을 프로세스마다 한 번만 남긴다(다시 시도하지 않는다).

**세션 답변**: 내보내기의 `last_reply`(배정됨·진행 중·계획 검토·제출 승인 대기·보류인 공모전의 세션이 마지막으로 끝낸 실행의 마지막 메시지, 3500자까지)를 받기마다 본다. `run_id`가 `harness_replies`에 기록된 것과 다르면 그 공모전 스레드에 "**세션 답변** · 월/일 시:분" 머리 줄과 본문을 보낸다(스레드가 없으면 알림처럼 열고, 그 첫 메시지에는 상태 줄과 버튼이 붙는다). 본문은 에이전트가 쓴 믿을 수 없는 글이므로 줄바꿈만 남기고 마크다운 기호(`\ * _ ~ | > # - [ ] ( ) < : @ ! . + =`와 백틱)를 모두 `\`로 막아 멘션·링크·서식·코드 블록이 되지 않게 하고, `allowed_mentions`는 비우며 링크 미리보기(embed)를 끈다(`flags` 4). 메시지마다 1900자까지, 줄이 들어가면 줄 끝에서 나누고 이스케이프를 그 문자와 떼지 않는다. 보낸 메시지 수를 `harness_replies.sent`에 적어 보내기가 중간에 실패하면 다음 받기에서 남은 것부터 보낸다. 기록이 없는 공모전(이 기능을 처음 배포한 뒤의 첫 받기, 처음 보는 공모전)의 답은 30분 안에 쓴 것만 보내고 더 오래된 것은 보낸 것으로 적기만 한다. 답은 웹의 진행·확인 필요 탭에도 접힌 글로 보이며, `GET /api/contest-harness`는 이를 소유자에게만 준다.

**최종 파일**: 내보내기의 제출 승인 대기 항목에는 `approved`(지금 요청에 대한 제출 승인이 기록됨)와 `final_files`(소유자가 승인하고 직접 접수할 서명된 PDF, 최대 20개: `name` 5~200자 한 줄이고 `.pdf`로 끝남, `sha256` 소문자 16진수 64자, `size` 바이트 또는 `null`, `pages` 1~100000 또는 `null`)가 붙는다. 다른 상태에 있거나 모양이 하나라도 다르면 자료 전체를 버린다. 이름에 제어 문자나 서식 문자(Unicode Cf: 방향 표시, 폭 없는 문자)가 있어도 버린다. 받기마다 `harness_finals`에 없는 해시가 있으면(처음 제출 승인 대기가 됐거나 파일이 바뀜) 하나씩 공모전 스레드에 알린다. 기본은 확인 필요 탭 링크를 단 안내("📎 이름 · 쪽수 · 크기")만 보낸다. `DISCORD_CONTEST_FINAL_ATTACH=1`(공모전 채널이 소유자만 보는 채널일 때만)이면 10MB 이하 파일은 `fetch_final`(새 `request_id`, `by`는 `dashboard:<소유자 메일>`)로 받아 내용의 SHA-256이 그 해시와 같고 `%PDF-`로 시작하는지 다시 확인한 뒤 첨부로 올리고 바로 버린다. 10MB를 넘으면(디스코드가 크기로 거절해도) 링크 안내로 대신한다. `size`가 `null`이면 보내지 않는다. 파일을 다 보내면 "📄 최종 PDF n개" 목록(파일마다 이름·쪽수·크기, 받을 수 없으면 그렇다고)과 공모전 버튼을 한 메시지로 보낸다. **제출 승인 버튼**은 목록의 모든 해시가 `harness_finals`에 있을 때만(모두 첨부나 안내로 소유자에게 갔을 때) 붙고, `size`가 `null`이거나 해시·PDF 확인에 실패한 파일이 하나라도 있으면 붙지 않으며 그렇다고 적는다. 스레드 첫 메시지·알림, 대시보드 버튼, `approve_submit` 명령 실행도 같은 조건을 따른다(공모전 봇이 없으면 모든 파일의 `size`가 있을 때). 승인이 기록됐으면 버튼을 빼고 "제출 승인됨: 직접 접수"를 적는다. 승인은 파일에 묶인다: `approve_submit`은 내보내기의 `request_token`을 `expected_request`로 보내고, 하네스는 최종 파일의 sha256이 든 준비 기록이 바뀔 때마다 그 토큰을 바꾸므로 파일이 바뀐 뒤의 예전 승인은 거절된다. 받기 한 번에 파일 4개, 최종 파일 일 전체 3분까지이고, 받기나 보내기가 실패한 파일은 30분 뒤에 다시 한다(그동안 그 공모전의 나머지도 기다린다). 같은 해시는 다시 보내지 않는다. 확인 필요 탭은 소유자에게 파일 목록과 내려받기 링크(`GET /api/contest-harness/finals/{id}/{sha256}`, 누를 때마다 VM에서 받는다)를 보인다. 내려받기는 브라우저가 `Sec-Fetch-Site: same-origin`으로 표시한 요청만 받고(다른 사이트에서 연 링크가 VM 받기를 일으키지 않도록) `HEAD`는 405다. 받기는 명령 채널에서 한 번에 하나다. PDF는 에이전트가 만든 믿을 수 없는 파일이라 서버는 열거나 그리지 않고, 내용은 DB·파일·로그 어디에도 남기지 않는다.

### 공모전 스레드에 쓰기

`DISCORD_CONTEST_GATEWAY=1`이고 공모전 봇과 명령 연동이 켜져 있으면, 공모전 봇은 gateway 연결에 intent `GUILDS`·`GUILD_MESSAGES`·`MESSAGE_CONTENT`를 넣어 소유자가 공모전 스레드에 쓴 글을 그 공모전의 세션에 전달한다. 답하기 버튼(모달)도 그대로 쓸 수 있다.

- 대상: 작성자가 `DISCORD_OWNER_USER_ID`이고 봇·웹훅이 아닌, `DISCORD_GUILD_ID` 서버의 보통 메시지(답장 포함)이면서 채널이 `contest_threads`에 있는 스레드인 것만. 다른 사용자의 글, 멘션, 다른 채널은 보지 않는다. `//`로 시작하는 글은 소유자의 메모로 보고 넘긴다.
- 전달: 앞뒤 공백을 뺀 글(4000자까지)을 그대로 `answer` 명령(`by`는 `discord:<사용자 id>`)으로 보낸다. 답하기 모달과 같이 표준 입력의 JSON으로 VM에 간다. `request_id`는 Discord 메시지 id에서 정해지므로, 재연결(resume) 뒤나 재시작 뒤 같은 메시지가 다시 와도 같은 요청이다(대시보드의 `harness_commands`와 VM이 처음 결과를 돌려준다). 글을 받으면 그 메시지에 ⏳를 달고, 성공하면 ✅, 실패하면 ❌와 VM의 고정 메시지·코드 한 줄을 답장으로 단 뒤 ⏳를 뗀다. 명령은 하나씩 차례로 처리하고, 하나에 120초를 넘기지 않는다.
- 제한: 4000자가 넘으면 "너무 길어요(4000자)"만 답한다. 첨부는 읽지 않고 "첨부는 아직 못 읽어요"를 답하며, 글이 함께 있으면 글은 전달한다. 1분에 6개까지 전달하고 넘으면 그 1분에 한 번 "조금 천천히 보내 주세요. 1분에 6개까지 전달해요."라고 답한다. 처리를 기다리는 글이 8개를 넘으면 1분에 한 번 다시 보내 달라고 답한다. 서버가 멈출 때 아직 기다리던 글에는 "재시작 중이라 못 보냈어요, 다시 보내주세요"를 답하고(모두 합쳐 3초 안에서) 그 수를 로그에 남긴다. 봇의 모든 답은 멘션을 끈다(`allowed_mentions` 비움).
- 그 뒤: 성공하면 받기를 하나 앞당기고(1분에 한 번 제한), 세션이 그 실행을 끝내면 마지막 메시지가 받기에서 **세션 답변**으로 스레드에 오고(위 '공모전 명령'), 바뀐 상태·확인 필요는 지금처럼 스레드 알림으로 온다. 스레드에 쓰기가 켜진 동안 새로 연 스레드의 첫 메시지 끝에는 "💬 여기 그냥 쓰면 세션에 전달돼요"가 붙는다.
- 연결(두 봇의 gateway 공통): `GET /gateway/bot`으로 주소를 받아 연결하고, heartbeat를 보내며 ACK가 없으면 끊고 이어 받는다(resume). 끊기면 1초부터 2분까지 두 배씩 늘려 다시 연결하며, 세션이 1분 넘게 살아 있었을 때만 1초로 돌아간다. 세션이 살아 있으면 이어 받아 놓친 글과 interaction도 받는다. 이어 받을 수 없다는 답(op 9)이면 1~5초 기다렸다 새 세션을 연다. 새 세션은 24시간에 900번까지만 열고, 넘으면 `discord contest bot gateway: stopped: 900 new sessions in 24 hours; …` 한 줄을 남기고 멈춘다(Discord의 하루 1000번 한도 아래). 인증 실패(4004)나 intent 문제(4013·4014) 같은 설정 오류면 다시 연결하지 않고 멈춘다. 서버를 멈추면(SIGTERM) 연결을 닫고 끝난다.
- 로그: 상태 변화만 남긴다(`discord contest bot gateway: connected`·`ready`·`resumed`·`disconnected: … reconnecting in …`·`stopped`, 서버 상태 봇은 `discord bot gateway: …`). 글 내용·토큰은 남기지 않는다.

### 공모전 봇 패널

음악 봇의 조작판처럼 공모전 봇은 `DISCORD_CONTEST_CHANNEL_ID`에 embed 메시지 하나(패널)를 두고 고쳐 쓴다. 알림(새 게이트 통과·보류·계획 검수·제출 승인 대기·받기 실패)은 지금처럼 보통 메시지로 따로 온다.

- 고쳐 쓰기: 하네스 받기(5분마다, 실패한 받기도)가 끝날 때마다 패널을 지금 보기로 다시 그려, 마지막으로 보낸 것과 다를 때만 고친다(성공한 받기는 받은 시각이 바뀌므로 보통 5분마다 한 번). 메시지 id와 보기는 `discord_panels`([데이터 모델](data-model.md) 3절)에 둬서 재시작 뒤에도 같은 메시지를 고친다. 패널이 없거나 지워졌으면(고치기가 404) 새로 올리고 id를 바꿔 적는다. 채널 설정을 바꾸면 새 채널에 새 패널을 올린다(예전 메시지는 남는다). 새로 올린 패널은 고정을 시도하고, 권한이 없으면(403) 고정 없이 둔다. 하네스 받기가 꺼져 있으면 받기가 없으므로 패널도 올리지 않는다.
- 내용: 제목 `🏁 공모전 하네스`(누르면 대시보드 `#/hackathons/progress`), 위에 마지막 받기 시각(Discord 시각 표기 `<t:…>`라 보는 사람의 시간대와 "n분 전"으로 보인다), 마지막 받기가 실패했으면 실패 코드와 실패가 시작된 때, 하네스의 상태별 수. 색은 받기 실패 빨강, 확인할 것이 있으면 노랑, 없으면 초록, 자료가 없으면 회색. 아래 칸은 보기마다 다르다.
  - 진행(기본): 진행 중(게이트 통과·배정됨·진행 중) 마감 순 15개(D-day·레벨·상태), 확인 필요(제출 승인 대기·계획 검수 대기·보류, 막힘 코드가 있는 다른 공모전) 5개, 마감 임박 5개.
  - 확인 필요: 제출 승인 대기(마감·점수), 계획 검수 대기, 보류(질문 2개), 막힘 코드(코드 4개와 다음 조치)를 칸마다 15개.
  - 마감 임박: 게이트 통과·배정됨·진행 중·계획 검수 대기·제출 승인 대기·보류인 공모전 중 마감이 오늘부터 7일 안인 것(상태·레벨).
  - 통과 목록: 게이트 통과 상태인 공모전(레벨·우선순위, 명령 연동이 켜져 있으면 진행/보류 표시, 마감 빠듯). 진행/보류 표시와 자동 시작 상태는 채널을 볼 수 있는 모두에게 보이므로, `DISCORD_CONTEST_CHANNEL_ID`는 소유자만 볼 수 있는 채널이어야 한다.
  하네스 글은 알림과 같이 escape하고, 제목은 60자·질문은 100자로 줄인다. 칸마다 900자(Discord 한도 1024자), 상태별 수는 400자 안에 줄 단위로 넣고 남는 것은 "… 외 n건"으로 센다. 전체도 Discord embed 한도(6000자, 칸 25개) 안이다.
- 버튼: 첫 줄에 보기 버튼 진행·확인 필요·마감 임박·통과 목록(보이는 보기는 파란색), 둘째 줄에 새로고침과 대시보드 링크 버튼, 명령 연동이 켜져 있으면 셋째 줄에 자동 시작 켜기/끄기 버튼(지금 상태의 반대를 누르는 버튼이고 머리말에 "자동 시작 · 켜짐/꺼짐", 멈췄으면 그 코드가 보인다. 누르면 그 상태로 정하고 패널을 그 자리에서 다시 그린다). 보기 버튼은 그 메시지를 그 보기로 다시 그리고(새 메시지도, 본인에게만 보이는 답도 없다) 보기를 저장해 다음 고쳐 쓰기에도 유지한다. 새로고침은 저장된 마지막 자료로 다시 그리고 받기를 하나 앞당기며, 받기가 끝나면 패널이 바뀐 만큼 고쳐진다. 앞 받기를 시작한(또는 앞당긴) 지 1분이 안 됐으면 앞당기지 않으므로 몇 번을 눌러도 ssh는 1분에 많아야 한 번 더 열린다. 버튼은 소유자만 누를 수 있다.

### 소유자 체크리스트 (서버 상태 봇)

값은 소유자가 서버 `server.env`에 직접 넣는다. 저장소·채팅·로그에 붙여 넣지 않는다.

1. [Discord Developer Portal](https://discord.com/developers/applications) → **New Application**으로 앱을 만든다. **General Information**의 **Application ID** → `DISCORD_APP_ID`.
2. **Bot** 탭 → **Reset Token**으로 토큰을 만들어 바로 `DISCORD_BOT_TOKEN`에 넣는다(다시 볼 수 없다). Privileged Gateway Intents는 모두 끈 채로 둔다(명령은 intent 없이 gateway로 온다). 남이 초대하지 못하게 **Installation**에서 Install Link를 None으로 바꾼 뒤 **Bot**의 **Public Bot**을 끈다.
3. 서버 초대: **OAuth2** → **URL Generator**에서 scope `bot`·`applications.commands`, Bot Permissions `View Channels`·`Send Messages`를 골라 나온 주소로 자기 서버에 초대한다. 알림 채널이 비공개면 채널 권한에서 봇에게 보기·보내기를 허용한다.
4. Discord 앱 **설정 → 고급 → 개발자 모드**를 켜고 우클릭 → ID 복사로 서버 ID → `DISCORD_GUILD_ID`, 알림 채널 ID → `DISCORD_CHANNEL_ID`, 자기 사용자 ID → `DISCORD_OWNER_USER_ID`.
5. 서버 `server.env`에 위 다섯 키를 넣고 `sudo systemctl restart dashboard`. 로그(`journalctl -u dashboard`)에 `discord bot off`가 없어야 하고(있으면 이름이 찍힌 변수를 고친다), `discord commands:`도 없어야 한다.
6. Developer Portal **General Information**의 **Interactions Endpoint URL**은 비워 둔다. 값이 있으면 Discord가 명령을 gateway가 아닌 그 주소로 보낸다. 서버가 시작할 때 스스로 비우며, 로그에 `Interactions Endpoint URL not removed`가 있으면 직접 지우고 저장한다. 로그에 `discord bot gateway: ready`가 나와야 한다.
7. 확인: 그 서버의 채팅창에서 `/status` → 나만 보이는 요약(판정·CPU·메모리·그래픽카드·디스크·꺼진 서비스·`#/server` 링크). 다른 계정으로 쓰면 거절 문구. 알림은 덜 중요한 감시 서비스 하나를 3분쯤 멈췄다 다시 켜면 `🔴 서비스 꺼짐`과 `🟢 서비스 다시 켜짐` 두 메시지가 온다.

끄려면 세 키(`DISCORD_BOT_TOKEN`·`DISCORD_APP_ID`·`DISCORD_CHANNEL_ID`)를 비우고 재시작한다. 공모전 봇을 쓰면 `DISCORD_GUILD_ID`·`DISCORD_OWNER_USER_ID`는 남긴다.

### 공모전 봇 켜기 (소유자)

서버 상태 봇과 다른 이름·아이콘으로 보이도록 애플리케이션을 하나 더 만든다. 값은 서버 `server.env`에만 넣는다.

1. [Discord Developer Portal](https://discord.com/developers/applications) → **New Application**으로 새 앱을 만든다(이 이름이 봇 이름이다). **General Information**에서 **App Icon**을 올리고, **Application ID** → `DISCORD_CONTEST_APP_ID`.
2. **Bot** 탭 → **Reset Token**으로 토큰을 만들어 바로 `DISCORD_CONTEST_BOT_TOKEN`에 넣는다(다시 볼 수 없다). 필요하면 여기서 봇 아이콘도 바꾼다. Privileged Gateway Intents는 끈 채로 둔다(스레드에 쓰기를 켤 때만 아래 8에서 MESSAGE CONTENT INTENT를 켠다). **Installation**에서 Install Link를 None으로 바꾼 뒤 **Bot**의 **Public Bot**을 끈다.
3. 서버 초대: **OAuth2** → **URL Generator**에서 scope `bot`·`applications.commands`, Bot Permissions `View Channels`·`Send Messages`·`Create Public Threads`·`Send Messages in Threads`·`Manage Threads`(끝난 공모전의 스레드를 보관·잠근다)·`Embed Links`(패널이 embed라 필요하다. 알림 안 링크는 `<…>`로 감싸 미리보기를 만들지 않는다)·`Read Message History`·`Add Reactions`(스레드에 쓰기의 ⏳·✅·❌)를 골라 나온 주소로 서버 상태 봇이 있는 같은 서버에 초대한다. 주소는 `https://discord.com/oauth2/authorize?client_id=<Application ID>&scope=bot+applications.commands&permissions=326417599552` 모양이다. 이미 예전 권한(`309237664768`이나 `3072`)으로 초대했다면 다시 초대하거나, 서버 설정 → 역할(또는 알림 채널 권한)에서 공모전 봇에게 빠진 `Embed Links`·`Create Public Threads`·`Send Messages in Threads`·`Manage Threads`·`Read Message History`·`Add Reactions`를 켠다. `Manage Threads`가 없으면 끝난 공모전의 스레드가 열린 채로 남는다. 패널을 고정하려면 알림 채널 권한에서 `Pin Messages`도 켠다(선택).
4. 알림 채널: 개발자 모드에서 공모전 알림을 받을 채널을 우클릭 → ID 복사 → `DISCORD_CONTEST_CHANNEL_ID`(서버 상태 알림과 같은 채널이어도 된다). 비공개 채널이면 채널 권한에서 이 봇에게 보기·보내기를 허용한다. `DISCORD_GUILD_ID`·`DISCORD_OWNER_USER_ID`는 서버 상태 봇과 같은 값을 쓴다(서버 상태 봇이 없으면 위 체크리스트 4처럼 넣는다).
5. 서버 `server.env`에 `DISCORD_CONTEST_BOT_TOKEN`, `DISCORD_CONTEST_APP_ID`, `DISCORD_CONTEST_CHANNEL_ID`를 넣고 `sudo systemctl restart dashboard`. 로그에 `discord contest bot off`(있으면 이름이 찍힌 변수를 고친다)와 `discord contest commands:`가 없어야 한다.
6. 새 앱의 **General Information** → **Interactions Endpoint URL**은 비워 둔다(서버 상태 봇과 같다). 로그에 `discord contest bot gateway: ready`가 나와야 한다.
7. 확인: 알림 채널에 공모전 봇 이름·아이콘의 패널이 있고(받기가 끝난 뒤), 버튼을 누르면 새 메시지 없이 그 패널이 바뀐다. 채팅창에서 `/contest`를 고르면 채널에 목록 메시지가 온다. 다른 계정으로 버튼을 누르면 그 계정에만 "권한 없음"이 보인다. 서버 상태 봇의 명령 목록에는 `/contest`가 없다(재시작 때 사라진다). 알림은 하네스 자료가 다음에 바뀔 때 공모전 봇 이름으로 온다.
8. 스레드에 쓰기(선택): Developer Portal → **Bot** → **Privileged Gateway Intents** → **MESSAGE CONTENT INTENT**를 켜고 저장한다. 공모전 봇의 역할(또는 알림 채널 권한)에 `View Channel`·`Read Message History`·`Send Messages in Threads`·`Add Reactions`가 있는지 본다. 서버 `server.env`에 `DISCORD_CONTEST_GATEWAY=1`을 넣고 `sudo systemctl restart dashboard`. 로그에 `discord contest bot gateway: ready`가 나와야 하고, `stopped: close 4014`면 MESSAGE CONTENT INTENT가 꺼져 있는 것이다(그동안 공모전 봇은 명령·버튼에도 답하지 않는다). 확인: 공모전 스레드에 글을 쓰면 ⏳가 붙었다가 ✅(또는 ❌와 이유)로 바뀐다. `//`로 시작한 글에는 아무것도 붙지 않는다. 끄려면 `DISCORD_CONTEST_GATEWAY`를 지우고 재시작한다.

끄려면 세 `DISCORD_CONTEST_*` 키(토큰·앱 ID·채널)를 비우고 재시작한다. 공모전 알림·`/contest`·패널 고쳐 쓰기가 Discord에서 멈추고(패널 메시지는 남으며 버튼은 실패로 보인다) 로그에 `discord contest bot off`가 한 줄 남는다.

## Gmail·Microsoft 메일 설정

1. Google Cloud 콘솔의 같은 OAuth 클라이언트에 승인된 redirect URI `https://<서버>.<tailnet>.ts.net/api/mail/gmail/callback`(`GOOGLE_REDIRECT_URL`과 같은 출처)을 추가하고 Gmail API를 사용 설정한다. `gmail.readonly`는 제한된 범위라 미심사 앱 경고가 나온다(동의 화면 데이터 액세스에 등록하려면 심사용 사유가 필요해 등록하지 않았다). 메일 화면의 `계정 추가` → Gmail에서 연결할 Google 계정을 고른다(로그인 계정과 달라도 되며 `DASHBOARD_ALLOWED_EMAILS`와 무관).
2. Microsoft Entra 관리 센터 → 앱 등록에서 '모든 조직 디렉터리의 계정 및 개인 Microsoft 계정'으로 웹 앱을 만들고 redirect URI `https://<서버>.<tailnet>.ts.net/api/mail/microsoft/callback`을 등록한다. API 권한에 Microsoft Graph 위임 `Mail.Read`·`offline_access`를 추가하고 클라이언트 암호를 만든다.
3. 서버 `server.env`에 `MICROSOFT_CLIENT_ID`·`MICROSOFT_CLIENT_SECRET`·`MICROSOFT_REDIRECT_URL`을 넣고 서비스를 재시작한다. 클라이언트 암호는 만료일이 있으므로 만료 전에 새로 만들어 바꾼다.
4. 네이버는 2025-11-19부터 POP3·IMAP·SMTP에 2단계 인증과 애플리케이션 비밀번호만 받는다(평소 로그인 비밀번호는 `NO [AUTH] … Authentication failed`로 거부되어 메일 화면에 `메일 서버가 로그인을 거부했습니다`로 보인다). 네이버 ID → 보안설정에서 2단계 인증을 켜고 애플리케이션 비밀번호 관리에서 12자리 비밀번호를 만든다. 네이버 메일 → 환경설정 → POP3/IMAP 설정에서 IMAP/SMTP 사용을 '사용함'으로 저장한다(저장 확인 창이 떠야 켜진 것이다). 메일 화면에는 아이디 또는 전체 주소와 그 애플리케이션 비밀번호를 넣는다.
