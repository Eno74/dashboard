# dashboard 필수 규칙

- 비밀값(API 키, OAuth 토큰, 계정 비밀번호)은 코드·커밋·로그에 넣지 않는다. 서버는 환경변수로만 읽는다.
- 외부 연동은 조회만 한다. 예외: Google Calendar `primary` 일정의 추가·수정·삭제·이동(사용자 승인). `docs/features.md` "범위 밖" 항목(eclass 제출·발송, 비밀번호 보관)은 구현하지 않는다.
- 공식 API가 없는 연동(eclass, FOR-S)은 연동별 모듈로 격리한다. 하나가 깨져도 나머지는 동작해야 한다.
- `docs/features.md` 기술 스택에 없는 의존성은 추가하기 전에 묻는다.
- Go를 바꾸면 `gofmt -l .` 출력이 비어 있고 `go vet ./...`가 통과해야 완료다. `*_test.go`가 있으면 `go test ./...`도 통과해야 한다.
- 확장을 바꾸면 `npm --prefix extension run compile`과 `npm --prefix extension test`가 통과해야 완료다. Node가 없어 실행하지 못했으면 미검증이라고 보고한다.
- 서버를 띄워서(`go run`) 확인하지 않는다. 바인드 주소가 운영 서버 전용이다. 핸들러는 `httptest`로 확인한다.
- 커밋·푸시·머지는 사용자가 요청할 때만 한다.
