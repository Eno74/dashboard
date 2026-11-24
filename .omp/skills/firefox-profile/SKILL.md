---
name: firefox-profile
description: 사용자가 준 Firefox Profiler 기록(.json.gz)으로 애니메이션 끊김·전환 성능을 분석할 때 사용. 프레임 지연, 스레드별 CPU, 컴포지터 밖 애니메이션, 구간별 핫 함수를 뽑는다.
---

# Firefox 성능 기록 분석

사용자는 보통 Firefox Profiler에서 내보낸 `Firefox <날짜> profile.json.gz`를 준다(예: 시작화면 ↔ 대시보드 퇴장·입장 전환 기록). 기록 파일은 저장소에 복사하지 않는다(방문 URL이 들어 있다).

## 1. 전체 요약

```bash
node .omp/skills/firefox-profile/analyze.mjs "<profile.json.gz>"
```

출력 순서:
1. 스레드 목록. 기본 분석 대상은 마커가 가장 많은 `GeckoMain tab`(대개 대시보드 탭). 다르면 `--thread N`.
2. 그 스레드의 마커 총시간 상위.
3. **CSS 애니메이션/트랜지션과 `compositor=false` 여부.** false면 매 프레임 메인 스레드 리페인트다(`filter`, `border-color`, `backdrop-filter` 대상 등).
4. 컴포지터 `CONTENT_FRAME_TIME` 중 33ms 초과 프레임 시각 → 끊긴 구간.
5. 250ms 단위 CPU(ms): 페이지 메인 / Renderer / Compositor. 값이 큰 구간이 전환 애니메이션 구간이다.

## 2. 구간 핫 함수

끊긴 구간을 골라 포함 시간(inclusive) 상위 함수를 본다:

```bash
node .omp/skills/firefox-profile/analyze.mjs "<profile.json.gz>" --from 10.4 --to 11.1
```

## 해석

| 상위에 보이는 것 | 의미 | 대응 |
|---|---|---|
| `nsLayoutUtils::PaintFrame`, `DisplayList building`, `WebRender display list` | 매 프레임 다시 그림 | `filter`/`blur`/`backdrop-filter`/색 트랜지션을 애니메이션 중에 빼거나 `opacity` 겹친 층으로 대체 |
| `PresShell::DoFlushPendingNotifications Layout`, `Styles` 큼 | 레이아웃·스타일 재계산 | `height`/`flex-basis` 애니메이션, 매 프레임 DOM 측정 확인 |
| JS 함수·React(`performWorkOnRoot` 등) 큼 | 스크립트 | 애니메이션 중 렌더·데이터 처리 미루기 |
| Renderer `RenderThread::UpdateAndRender` 큼, 페이지 메인은 작음 | GPU 합성 부담 | 큰 반투명·블러 층 수 줄이기 |

- `element.animate()`(Web Animations API)는 CSS 마커로 나오지 않는다. 그 구간은 CPU 표와 핫 함수로 판단한다. 이 저장소의 포털 전환은 `web/src/space/portalTransition.ts`의 `element.animate()`다.
- `transform`·`opacity`만 바꾸는 애니메이션은 컴포지터에서 돈다. 다른 속성이 섞이면 메인 스레드로 떨어진다.

## 보고

- 구간(초), 프레임 지연(ms), CPU(ms), 상위 함수를 표로 제시하고 원인을 코드 위치(파일·선택자·키프레임)와 연결한다.
- 수정 후에는 같은 조작을 다시 기록해 달라고 요청하고 같은 구간 수치로 전후 비교한다.
- `profileGatheringLog`·URL 등 개인 정보는 보고에 넣지 않는다.
