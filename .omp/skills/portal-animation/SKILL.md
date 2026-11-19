---
name: portal-animation
description: 시작화면↔대시보드 전환(검색창 포털, 하늘 확대, 위젯 입장·퇴장)이나 그 밖의 화면 애니메이션을 만들거나 고칠 때 사용. 대칭 규칙, 컴포지터 전용 속성, 정리 처리, 성능 확인.
---

# 포털 전환 애니메이션

코드: `web/src/lib/portalTransition.ts`(`preparePortal`, `useWidgetEntrance`, `returnThroughSearch`, `useStartReturn`), `web/src/start/SearchBox.tsx`(시작), `web/src/styles/shared.css`(`.app-space` 하늘, `follow-receding-search`).

## 흐름

- **입장**: 검색창 더블클릭 → `preparePortal`이 검색창 중심을 저장하고 `.app-space`에 `--portal-x/y`를 넣음 → 하늘이 그 점을 향해 확대·회전·어두워짐(CSS 전환 950ms) → 검색창 애니메이션 끝나면 해시 이동 → 대시보드 검색창이 날아와 자리 잡음(`SEARCH_ARRIVE_MS`) → 그 뒤 위젯이 검색창에서 나옴(`WIDGET_MS`, `WIDGET_STAGGER_MS` 간격).
- **퇴장**: 위젯이 역순으로 검색창에 들어감 → 검색창이 커졌다가 시작화면 위치로 이동 → 해시 이동 → 하늘 복귀, 시작화면 요소가 날아와 자리 잡음.
- **위젯 ↔ 페이지(주식·공모전)**: 클릭하는 순간 고른 위젯을 정적 복사본(`makeGhost`, `body`에 붙음)으로 바꾸고, 복사본과 하늘이 전체 여정(`TRIP_MS` = `DIVE_MS` + `LAND_MS`, `LOG_FULL`)을 애니메이션 하나씩으로 끝까지 간다. 그래서 해시 이동과 첫 렌더가 메인 스레드를 막아도 중간에 멈추지 않는다. 가는 길: 다른 위젯은 `DIVE_MS` 동안(`LOG_FIRST`) 바깥으로 날아가고 → 해시 이동 → 페이지 패널은 복사본이 사라지는 동안 그 뒤에서 커지며 나온다(`LOG_SECOND`). 오는 길은 거꾸로: 클릭 순간부터 하늘이 대시보드 깊이로 돌아가고(`body:has(.portal-leaving)`), 페이지가 줄어드는 동안(`LOG_FIRST`) 복사본이 날아와 불투명해지고 → 해시 이동 → 다른 위젯이 날아 들어오며(`LOG_SECOND`) 그 위젯은 복사본이 내려앉을 때까지 숨어 있다. 두 방향 모두 첫 렌더가 늦은 만큼 두 번째 절반의 `currentTime`을 앞당겨 여정에 맞춘다. 출발점(`dive`)은 목적지 해시별이라 다른 경로로 떠나면 지워진다. 페이지는 패널(카드)이 많으면 첫 렌더가 길어지므로 목록을 나눠 그린다(공모전 48개씩).

## 규칙

1. **입장과 퇴장은 대칭.** 시간·간격·크기(`WIDGET_START_SCALE`)·이징을 같은 상수로 쓰고, 퇴장은 마지막에 나온 위젯부터 들어간다.
2. **이징은 ease-out(`WIDGET_EASING`).** 너무 날카로운 곡선(`.16, 1, .3, 1`)은 첫 프레임에 경로의 1/3을 가서 중간에서 나오는 것처럼 보였다.
3. **투명도는 위치와 같은 이징으로 0↔1.** 중간 키프레임으로 페이드 시점을 따로 두면, 전체 이징 기준 offset이라 빠른 ease-out에서 보이는 순간이 경로 중간이 된다. 시간 기준 offset이 필요하면 이징을 애니메이션이 아니라 첫 키프레임에 둔다.
4. **`transform`·`opacity`만 애니메이션한다.** `filter`(`blur`, `brightness`), `backdrop-filter`, 색 전환은 컴포지터 밖이라 매 프레임 다시 그린다. 어둡게 하기는 검은 층의 `opacity`로 한다.
5. **react-grid-layout이 소유한 transform을 건드리지 않는다.** 위젯은 `.widget-frame`(안쪽)을 움직이고, 움직이는 동안 `.portal-widgets`/`.portal-returning`이 `.widget`의 `overflow`를 `visible`로 연다.
6. **효과 정리.** `useLayoutEffect` 안에서 만든 애니메이션은 cleanup에서 `cancel()`한다. 취소된 애니메이션의 `finished` 처리(클래스 제거 등)는 `active` 플래그로 막는다. StrictMode가 효과를 두 번 실행해 첫 실행의 정리가 두 번째 실행의 클래스를 지운 적이 있다(위젯이 칸 모양으로 잘림).
7. **측정 후 레이아웃이 움직이지 않게.** 출발점은 마운트 때 잰다. 스크롤바가 생겨 옆으로 밀리지 않도록 `html { scrollbar-gutter: stable }`.
8. **하늘 변형 여유.** 회전·오버슈트 동안 모서리가 비지 않게 정지 배율을 1보다 크게 둔다(16:9에서 5°는 약 1.16배 필요, 기준점이 가운데가 아니면 더).
9. **동작 줄이기**: `prefers-reduced-motion: reduce`면 애니메이션 없이 바로 이동한다. 새 애니메이션도 같은 분기를 둔다.

## 확인

- 개발 서버에서 입장 중간을 멈춰 상태를 본다: 브라우저 도구로 `document.getAnimations().forEach(a => a.pause())` 후 클래스·`overflow`·스크린샷 확인.
- 끊김은 `firefox-profile` skill로 기록을 분석한다. `CSS animations/transitions` 목록의 `compositor=false`와 33ms 넘는 프레임 구간을 본다.
- 개발 모드 React 비용(`runWithFiberInDEV`, `console.timeStamp`)은 배포 빌드에 없다.
