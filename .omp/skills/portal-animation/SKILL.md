---
name: portal-animation
description: 시작화면↔대시보드 전환(검색창 포털, 하늘 확대, 위젯 입장·퇴장)이나 그 밖의 화면 애니메이션을 만들거나 고칠 때 사용. 대칭 규칙, 컴포지터 전용 속성, 정리 처리, 성능 확인.
---

# 포털 전환 애니메이션

코드: `web/src/space/portalTransition.ts`(`preparePortal`, `dipSearch`, `useWidgetEntrance`, `returnThroughSearch`, `useStartReturn`), `web/src/start/SearchBox.tsx`(시작), `web/src/styles/shared.css`(`.app-space` 하늘, `.app-space-far` 성운), `web/src/space/spaceSky.ts`·`useSpaceSky.ts`(하늘 그림), `web/src/space/skyWarp.ts`(입장·퇴장 별빛 효과).

## 흐름

- **입장**(약 1.5초): 강도와 시간은 모두 `web/src/space/entryTuning.ts`에 있다(값 하나 바꾸면 조정 끝). 대시보드 하늘 깊이는 `applyEntryTuning`이 CSS 변수(`--dashboard-depth`, `--nebula-dashboard-depth`)로 넘긴다. 검색창 더블클릭 → `preparePortal`이 검색창 중심을 저장하고 `.app-space`에 `--portal-x/y`, `paceSky(ENTRY_MS, ENTRY_EASE)`를 넣음 → 하늘이 그 점을 향해 회전 없이 곧게 밀려 들어감(1.04 → `DASHBOARD_DEPTH`). 시작화면 요소는 `START_EXIT_MS` 안에 사라지고 그때 해시가 바뀐다(SearchBox 타이머) → 효과는 대시보드 위에서 보인다. 검색창은 pre-#68 속도 그대로다: `dipSearch`가 시작 검색창을 `SEARCH_DIP_MS` 동안 제자리에서 줄였다 키우고, 해시 이동 뒤 대시보드 검색창이 같은 시계(`startTime`)로 남은 부분을 이어받은 뒤 `SEARCH_ARRIVE_MS` 동안 위로 날아간다(경계에서 위치·크기·속도가 같다). 위젯은 검색창 도착이 `CARDS_AT_SEARCH_ARRIVAL`(85%)만큼 진행됐을 때(검색창 애니메이션 시계 기준) 소실점 쪽 깊이(`WIDGET_START_SCALE`)에서 한 덩어리로 나온다. 모든 카드를 같은 소실점으로 투영하므로 카드끼리 겹치지 않는다.
  - `warpIn`: 밝은 별마다 잔상(`STREAK_*`)을 매 프레임 그린다. 꼬리는 그 별이 `STREAK_TRAIL_MS` 전에 있던 자리에서 지금 자리까지이고, 카메라의 현재 배율(`.app-space`의 계산된 `transform`)로 구한다. 그래서 카메라가 빠를 때 길고 도착하면 사라진다. 잔상 캔버스(`.app-space-trail`)는 카메라 안, 별 층 바로 위·어둡게 하기 층 아래에 있어 별과 같은 중심·배율·시간·어둡기를 쓰고, 매 프레임 지운 뒤 잔상만 그린다. 그동안 별 점이 살짝(`STAR_DOTS_DIM`, `DOTS_DIM_MS`) 흐려진다. 도착 때는 은하 중심 빛 번짐(`BLOOM_OPACITY`)과 소실점 둘레 노출(`FLARE_OPACITY`)이 아주 약하게 지나간다. 색 번짐은 없앴다. #68은 효과가 해시 이동 전에 끝나 보이지 않았고, #71은 너무 강했다.
  - 예전 줄기는 한 번 그린 캔버스에 따로 배율 애니메이션(.92 → 1.16, 카메라와 다른 시간·이징)을 걸어 줄기가 별 위를 미끄러졌고, 어둡게 하기 층 위에 있어 별보다 밝았다. 잔상에 카메라와 다른 transform을 따로 걸지 않는다.
  - 예전에는 효과가 전부 시작화면(해시 이동 전 950ms)에서 끝났다. 해시가 바뀐 뒤부터 녹화하면 아무 효과도 보이지 않았다. 효과는 해시 이동 뒤에도 보이게 둔다.
- **퇴장**(입장보다 짧게): 위젯이 같은 투영으로 소실점 쪽 깊이로 들어감(먼 카드부터) → 검색창이 커졌다가 시작화면 위치로 이동(`SEARCH_RETURN_MS`, 위젯이 들어가는 동안 시작) → 해시 이동 → 하늘 복귀(`RETURN_MS`, `warpOut`의 약한 바깥쪽 잔상, 입장과 같은 방식), 시작화면 요소가 날아와 자리 잡음.
- **위젯 페이지(주식·공모전·메일)**: 한 번의 이동을 로그 곡선 하나로 보고 앞 절반(`LOG_FIRST`)은 떠나는 화면과 하늘, 뒤 절반(`LOG_SECOND`)은 도착하는 화면이 쓴다. 들어갈 때는 `diveIntoWidget` → `useDiveArrival`, 나올 때는 `surfaceToDashboard` → `useDashboardSurface`다. 나올 때 하늘은 `.page.portal-leaving`로 첫 프레임부터 같이 물러난다.
  - 나가는 길(돌아가기 버튼, 브라우저 뒤로가기)은 모두 해시를 먼저 바꾼다. `DivePage`가 `holdRoute`(`lib/route.ts`)로 퇴장이 끝날 때까지 페이지를 화면에 남긴다. 해시를 직접 바꾸는 퇴장 코드를 새로 만들지 않는다.
  - 스크롤은 앱이 맞춘다(`history.scrollRestoration = 'manual'`). 돌아오는 동안에는 `overflow-anchor: none`으로 브라우저의 스크롤 보정을 끈다.

## 규칙

1. **입장과 퇴장은 대칭.** 시간·간격·크기(`WIDGET_START_SCALE`)·이징을 같은 상수로 쓰고, 퇴장은 마지막에 나온 위젯부터 들어간다.
2. **이징은 ease-out(`WIDGET_EASING`).** 너무 날카로운 곡선(`.16, 1, .3, 1`)은 첫 프레임에 경로의 1/3을 가서 중간에서 나오는 것처럼 보였다.
3. **투명도는 위치와 같은 이징으로 0↔1.** 중간 키프레임으로 페이드 시점을 따로 두면, 전체 이징 기준 offset이라 빠른 ease-out에서 보이는 순간이 경로 중간이 된다. 시간 기준 offset이 필요하면 이징을 애니메이션이 아니라 첫 키프레임에 둔다.
4. **`transform`·`opacity`만 애니메이션한다.** `filter`(`blur`, `brightness`), `backdrop-filter`, 색 전환은 컴포지터 밖이라 매 프레임 다시 그린다. 어둡게 하기는 검은 층의 `opacity`로 한다.
5. **react-grid-layout이 소유한 transform을 건드리지 않는다.** 위젯은 `.widget-frame`(안쪽)을 움직이고, 움직이는 동안 `.portal-widgets`/`.portal-returning`이 `.widget`의 `overflow`를 `visible`로 연다.
6. **효과 정리.** `useLayoutEffect` 안에서 만든 애니메이션은 cleanup에서 `cancel()`한다. 취소된 애니메이션의 `finished` 처리(클래스 제거 등)는 `active` 플래그로 막는다. StrictMode가 효과를 두 번 실행해 첫 실행의 정리가 두 번째 실행의 클래스를 지운 적이 있다(위젯이 칸 모양으로 잘림).
7. **측정 후 레이아웃이 움직이지 않게.** 출발점은 마운트 때 잰다. 스크롤바가 생겨 옆으로 밀리지 않도록 `html { scrollbar-gutter: stable }`.
8. **하늘은 회전하지 않는다.** 카메라는 소실점을 향해 배율만 바꾼다(시작 1.04, 대시보드 `DASHBOARD_DEPTH`, 위젯 페이지 1.487). 방사형 별빛 줄기는 회전하는 하늘과 맞지 않는다. 모든 배율이 1 이상이면 기준점이 화면 안 어디든 모서리가 비지 않는다. 그래서 1 아래로 내려가는 오버슈트 이징을 쓰지 않는다.
   - 하늘은 사진이 아니라 워커가 WebGL로 한 번 그린 캔버스 두 장이다: 별(투명 배경, 전체 해상도)과 그 뒤의 성운(¼ 해상도). 성운은 `.app-space-far`가 카메라 안에서 되돌려 덜 확대된다(1.04 → `NEBULA_DASHBOARD_DEPTH` → 1.20, 별은 1.04 → `DASHBOARD_DEPTH` → 1.487). 가장 깊은 배율(`SKY_DEPTH`, 지금 1.487)에서 별 텍셀 하나가 기기 픽셀 하나가 되게 그리므로, 더 깊은 배율을 추가하면 `SKY_DEPTH`도 같이 바꾼다(아니면 그 깊이에서 흐려진다). 크기 상한은 별 층 4096²픽셀(64MB)이고 4K를 넘는 화면은 상한 안에서 그린다. 전환 중에는 다시 그리지 않는다(창 크기·DPR 변경 때만).
   - `bitmaprenderer` 캔버스는 `width`·`height` 속성이 고유 크기다. 비트맵을 넣기 전에 비트맵 크기로 맞추지 않으면 `object-fit: cover`가 300×150(2:1) 기준으로 늘린다.
   - 별빛 효과는 GPU와 같은 해시(`brightStars`, 단정밀도)로 별 위치를 CPU에서 찾는다. 별 층 표(`BRIGHT_LAYERS`, `STAR_HUES`)를 바꾸면 셰이더와 효과가 같이 바뀐다.
9. **동작 줄이기**: `prefers-reduced-motion: reduce`면 애니메이션 없이 바로 이동한다. 새 애니메이션도 같은 분기를 둔다.

## 확인

- 개발 서버에서 입장 중간을 멈춰 상태를 본다: 브라우저 도구로 `document.getAnimations().forEach(a => a.pause())` 후 클래스·`overflow`·스크린샷 확인.
- 끊김은 `firefox-profile` skill로 기록을 분석한다. `CSS animations/transitions` 목록의 `compositor=false`와 33ms 넘는 프레임 구간을 본다.
- 개발 모드 React 비용(`runWithFiberInDEV`, `console.timeStamp`)은 배포 빌드에 없다.
