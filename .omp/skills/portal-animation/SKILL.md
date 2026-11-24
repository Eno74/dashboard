---
name: portal-animation
description: 시작화면↔대시보드 전환(검색창 포털, 하늘 확대, 위젯 입장·퇴장)이나 그 밖의 화면 애니메이션을 만들거나 고칠 때 사용. 대칭 규칙, 컴포지터 전용 속성, 정리 처리, 성능 확인.
---

# 포털 전환 애니메이션

코드: `web/src/space/portalTransition.ts`(`preparePortal`, `useWidgetEntrance`, `returnThroughSearch`, `useStartReturn`), `web/src/start/SearchBox.tsx`(시작), `web/src/styles/shared.css`(`.app-space` 하늘, `.app-space-far` 성운, `follow-receding-search`), `web/src/space/spaceSky.ts`·`useSpaceSky.ts`(하늘 그림), `web/src/space/skyWarp.ts`(입장·퇴장 별빛 효과).

## 흐름

- **입장**: 검색창 더블클릭 → `preparePortal`이 검색창 중심을 저장하고 `.app-space`에 `--portal-x/y`를 넣음 → 하늘이 그 점을 향해 확대·회전·어두워짐(CSS 전환 `CAMERA_MS` 950ms) → 검색창 애니메이션 끝나면 해시 이동 → 대시보드 검색창이 날아와 자리 잡음(`SEARCH_ARRIVE_MS`) → 그 뒤 위젯이 검색창에서 나옴(`WIDGET_MS`, `WIDGET_STAGGER_MS` 간격).
  - 같은 순간 `warpIn`이 별빛 줄기(카메라가 가장 빠른 47% 무렵 최대), 도착 순간(72%)의 은하 중심 빛 번짐과 화면 가장자리 색 번짐을 시작한다. 모두 더블클릭 때 한 번 그린 층을 `transform`·`opacity`로만 움직이고 끝나면 지운다. 시간은 `CAMERA_MS`의 비율이라 하늘 속도를 바꾸면 같이 따라간다.
- **퇴장**: 위젯이 역순으로 검색창에 들어감 → 검색창이 커졌다가 시작화면 위치로 이동 → 해시 이동 → 하늘 복귀(`warpOut`의 약한 역방향 줄기), 시작화면 요소가 날아와 자리 잡음.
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
8. **하늘 변형 여유.** 회전·오버슈트 동안 모서리가 비지 않게 정지 배율을 1보다 크게 둔다(16:9에서 5°는 약 1.16배 필요, 기준점이 가운데가 아니면 더).
   - 하늘은 사진이 아니라 워커가 WebGL로 한 번 그린 캔버스 두 장이다: 별(투명 배경, 전체 해상도)과 그 뒤의 성운(¼ 해상도, 화면 밖으로 `NEBULA_MARGIN`만큼 더 그림). 성운은 `.app-space-far`가 카메라 안에서 되돌려 덜 확대된다(1.04 → 1.14 → 1.25, 별은 1.04 → 1.26 → 1.487). 가장 깊은 배율(`SKY_DEPTH`, 지금 1.487)에서 별 텍셀 하나가 기기 픽셀 하나가 되게 그리므로, 더 깊은 배율을 추가하면 `SKY_DEPTH`도 같이 바꾼다(아니면 그 깊이에서 흐려진다). 크기 상한은 별 층 4096²픽셀(64MB)이고 4K를 넘는 화면은 상한 안에서 그린다. 전환 중에는 다시 그리지 않는다(창 크기·DPR 변경 때만).
   - `bitmaprenderer` 캔버스는 `width`·`height` 속성이 고유 크기다. 비트맵을 넣기 전에 비트맵 크기로 맞추지 않으면 `object-fit: cover`가 300×150(2:1) 기준으로 늘린다.
   - 별빛 효과는 GPU와 같은 해시(`brightStars`, 단정밀도)로 별 위치를 CPU에서 찾는다. 별 층 표(`BRIGHT_LAYERS`, `STAR_HUES`)를 바꾸면 셰이더와 효과가 같이 바뀐다.
9. **동작 줄이기**: `prefers-reduced-motion: reduce`면 애니메이션 없이 바로 이동한다. 새 애니메이션도 같은 분기를 둔다.

## 확인

- 개발 서버에서 입장 중간을 멈춰 상태를 본다: 브라우저 도구로 `document.getAnimations().forEach(a => a.pause())` 후 클래스·`overflow`·스크린샷 확인.
- 끊김은 `firefox-profile` skill로 기록을 분석한다. `CSS animations/transitions` 목록의 `compositor=false`와 33ms 넘는 프레임 구간을 본다.
- 개발 모드 React 비용(`runWithFiberInDEV`, `console.timeStamp`)은 배포 빌드에 없다.
