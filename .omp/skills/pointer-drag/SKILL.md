---
name: pointer-drag
description: dashboard 웹에서 포인터로 끌어 순서를 바꾸거나 값을 조절하는 상호작용(링크·메모 순서, 달력 분할 바, 시작화면 아이콘)을 만들거나 고칠 때 사용. 클릭과 끌기 구분, 포인터 캡처 시점, 놓을 위치 표시.
---

# 포인터 끌기

기존 구현: `widgets/LinksWidget.tsx`(손잡이 `=`), `widgets/LinkList.tsx`(시작화면 아이콘, 2차원), `widgets/MemoWidget.tsx`, `widgets/CalendarMonthWidget.tsx`(분할 바). 네 곳 모두 `lib/usePointerDrag.ts`로 포인터 소유·임계값·캡처 시점·취소·정리·클릭 삼키기를 공유한다. 놓을 위치 계산, 재정렬 저장, 분할 바 높이 판단은 호출한 위젯에 둔다. 라이브러리를 추가하지 않고 Pointer Events로 만든다.

## 공통 훅

- `usePointerDrag({ threshold, axis, capture, onMove, onEnd })`의 `capture: 'threshold'`는 시작화면 링크처럼 임계값을 넘은 뒤에만 캡처해 일반 클릭을 보존하고, `'down'`은 손잡이·분할 바처럼 누르는 즉시 캡처한다.
- 취소·`lostpointercapture`·언마운트는 `onEnd`를 호출하지 않고 정리하며, 끌기 직후 click은 `consumeClick`으로 삼킨다. 새 끌기 위젯도 같은 훅을 쓴다.
- 아래 상태·규칙 절은 훅이 지키는 계약이다.

## 상태

```ts
interface Drag {
  pointerId: number;
  from: number;      // index being dragged (full-list index, not the filtered one)
  over: number;      // current drop index
  startX: number;
  startY: number;
  moved: boolean;    // passed the threshold
}
const DRAG_THRESHOLD = 4; // px; 6 for big touch targets like start-screen icons
const suppressClick = useRef(false);
```

## 규칙

1. **pointerdown**: 왼쪽 버튼만(`event.button === 0`), 저장 중이면 무시. 상태만 기록한다. 여기서 `setPointerCapture`를 **하지 않는다**.
2. **pointermove**: 임계값을 넘은 첫 순간에만 `event.currentTarget.setPointerCapture(event.pointerId)`, `moved: true`.
   - 누르자마자 캡처하면 click이 캡처한 요소로 재지정되어 안쪽 `<a>`가 열리지 않는다(시작화면 링크 버그).
3. **pointerup**: 상태를 지운다. `moved`였으면 `suppressClick.current = true`로 바로 뒤의 click을 삼키고, 위치가 바뀌었을 때만 저장한다. 끌지 않았으면 click이 원래대로 동작한다(링크 열기, 링크 손잡이는 수정 폼 열기, 분할 바는 토글). 메모 손잡이는 끌기 전용이고 읽기·수정은 행과 읽기 칸의 '수정' 버튼이 맡는다.
4. **pointercancel**: 상태만 지운다.
5. 링크 안에서 끌면 `<a draggable={false}>`로 브라우저 기본 링크 끌기를 막는다.

## 놓을 위치

- 목록 행은 끄는 동안 **DOM 순서를 바꾸지 않는다**. 캡처한 요소가 다시 만들어지면 끌기가 끊긴다. 대신 끄는 행은 흐리게(`.dragging`), 놓일 자리는 2~3px 선(`drop-above`/`drop-below`, 가로 배치면 `drop-before`/`drop-after`)으로 표시한다.
- 세로 목록: 행 중간선 기준(`clientY < rect.top + rect.height / 2`).
- 가로·줄바꿈 배치: 중심까지 거리가 가장 가까운 항목(`Math.hypot`).
- 끄는 항목이 포인터를 따라가야 하면 `transform: translate(dx, dy)`만 쓰고 `position: relative; z-index`로 올린다.
- 필터된 목록(예: 올바른 URL만 표시)에서는 저장할 전체 목록의 인덱스를 들고 다닌다.

## 크기·높이 조절 (분할 바)

- 시작 높이와 함께 `min`/`max`를 pointerdown에서 정하고 move마다 clamp한다.
- 놓으면 임계 거리(달력 40px) 기준으로 상태를 정하고, 놓은 높이에서 목표 높이로 애니메이션한다(`flex-basis` 키프레임). 클릭과 끌기 놓기의 이징을 다르게 줄 수 있다.
- 잡는 영역은 보이는 손잡이보다 크게(음수 margin으로 겹침), hover 시 손잡이를 키운다.

## CSS

- 끌 수 있는 요소에 `touch-action: none`(터치에서 스크롤 대신 끌기). 시작화면 아이콘처럼 넓은 영역이면 휴대폰 스크롤을 막으니 주의한다.
- `user-select: none`, 커서 `grab`/`grabbing` 또는 `row-resize`.

## 저장

위치가 바뀌면 `moveItem(list, from, to)`(`lib/links.ts`)로 새 목록을 만들어 위젯의 저장 흐름(`add-widget` 4절)으로 넘긴다. 저장 중 알림을 띄우고, 실패하면 서버 순서로 되돌린다.
