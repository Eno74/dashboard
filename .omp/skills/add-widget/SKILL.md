---
name: add-widget
description: dashboard에 새 위젯을 추가하거나 기존 위젯을 크게 고칠 때 사용. 공통 뼈대(캐시 먼저 표시·갱신·상태 표시), 등록, 저장 흐름, 설정 저장 위치, 스타일, 확인 목록.
---

# 위젯 추가

`docs/architecture.md` 7절이 절차의 기준이다. 이 skill은 기존 위젯(`web/src/widgets/*Widget.tsx`)에서 반복되는 코드 틀을 모은 것이다. 끌기 상호작용은 `pointer-drag`, 입장·퇴장 애니메이션은 `portal-animation` skill을 본다.

## 1. 데이터가 어디서 오는가

| 경우 | 할 일 |
|---|---|
| 기존 캐시만 읽음 (`caches.links`·`memo`·`timetable`·`weather`·`calendar`·`meals`) | 위젯 파일 + `registry.ts` 한 줄 + `lib/layoutConfig.ts` 자리 한 줄 |
| 새 서버 리소스 | 계약 먼저: `docs/data-model.md`, `docs/architecture.md` API 표, `internal/store/schema.sql`, `web/src/lib/model.ts`(주식 링크·공모전·메일 자료는 그 폴더의 `model.ts`). 그다음 `cmd/server/<resource>.go`+테스트(그 기능 패키지가 있으면 `internal/<기능>/`에, 라우트는 그 패키지의 `Register`), `lib/api.ts` 함수(기능 폴더가 있으면 그 폴더의 `api.ts`), `lib/cache.ts`의 `caches`, `lib/refresh.ts`의 `REFRESH_TARGETS`, `sources/server/index.ts` 갱신기 |
| 외부 조회 (서버 거치지 않음) | `sources/<연동>/`에 격리. README 기술 스택에 없으면 사용자에게 먼저 묻는다 |

import 방향: 화면 → `widgets` → 기능 모듈(`stockslink`·`mail`·`hackathons`의 `api.ts`·`model.ts`와 공용 계산 모듈) → `lib`. 위젯은 `sources`를 import하지 않고 `requestRefresh`만 부른다.

## 2. 공통 뼈대

```tsx
import { useEffect } from 'react';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import type { WidgetProps } from './types.ts';

export function ExampleWidget({ instance }: WidgetProps) {
  // Last cached copy on the first render: works offline and while the server is down.
  const cached = useCached(caches.example);

  useEffect(() => {
    void requestRefresh('example');
  }, []);

  return (
    <div className="example-widget">
      <CacheStatus cached={cached} label="예시" />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>}
      {/* render cached.data */}
      <LastUpdated cached={cached} />
    </div>
  );
}
```

- `requestRefresh`는 실패해도 throw하지 않고 `false`를 돌려준다. 캐시의 기존 자료·성공 시각은 유지된다.
- 미수집(`data === null && error === null`)과 빈 결과(`data: []`)를 구분해 표시한다. 둘 다 `CardState kind="empty"`, 불러오는 중은 `kind="loading"`, 실패는 `CacheStatus`(갱신 실패)나 `kind="error"`. 가짜 자료를 채우지 않는다.
- 제목·여백·본문 스크롤은 `WidgetFrame`(공통 `Card` 뼈대, `card-fill`)이 맡는다. 위젯은 본문만 그리고 자체 패널 배경·테두리를 두지 않는다.

## 3. 등록 (`web/src/widgets/registry.ts`, `web/src/lib/layoutConfig.ts`)

```ts
// registry.ts
{ type: 'example', title: '예시', component: ExampleWidget, minSize: { w: 3, h: 4 } },
// layoutConfig.ts, DASHBOARD_LAYOUT.slots: 추가할 때의 크기. `at`을 주면 기본 배치에도 들어간다
{ widget: 'example', w: 4, h: 6 },
// { widget: 'example', w: 4, h: 6, at: { x: 0, y: 0, order: 1 } }: 12열 위치와 좁은 화면 쌓는 순서
```

- `type`은 저장된 배치 문서의 키다. 배포 후 이름을 바꾸지 않는다.
- 크기는 12열·48px 줄 기준. 좁은 화면(8열·4열)에서는 열 수에 맞춰 잘린다. 자리를 정하지 않은 종류는 추가할 때 4×4로 놓인다.
- 저장된 배치가 있는 기기는 그대로다. `at`이 있는 위젯만 기본 배치를 쓰는 기기에 저절로 보이고, 나머지는 '위젯 추가'로 넣는다. `#/layout`에서 자리를 확인한다.
- `WidgetFrame`이 `WidgetBoundary`로 감싸므로 렌더 예외는 그 위젯 자리만 오류로 바뀐다.

## 4. 서버에 저장하는 위젯

`LinksWidget.tsx`의 `commit`이 기준 구현이다.

```tsx
const [pending, setPending] = useState<T | null>(null);
const [state, setState] = useState<SaveState>({ kind: 'idle' });
const shown = pending ?? cached.data;

async function commit(next: T): Promise<boolean> {
  const checked = validate(next);                       // 1. 입력 검증
  if ('error' in checked) { setState({ kind: 'failed', message: checked.error }); return false; }
  setPending(checked.value);                            // 2. 화면 먼저 반영
  setState({ kind: 'saving' });
  try {
    await putExample(checked.value);                    // 3. 서버 저장
  } catch (err) {
    setPending(null);                                   //    실패: 서버 값으로 되돌림
    setState({ kind: 'failed', message: errorMessage(err) });
    return false;
  }
  const refreshed = await requestRefresh('example');    // 4. 다시 받아 캐시 갱신
  if (refreshed) setPending(null);
  setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
  return true;
}
```

표시: `{state.kind === 'saving' && <Toast>…저장하는 중입니다…</Toast>}` + `<SaveMessage state={state} />` (`SaveStatus.tsx`). 서버가 받기 전에는 '저장됨'으로 보이지 않는다. 폼은 `commit`이 `true`일 때만 닫는다.

## 5. 위젯 설정은 어디에

| 값 | 저장 위치 | 예 |
|---|---|---|
| 위젯 인스턴스의 설정 (학기, 학사, 달력 보기 등) | `instance.config` → `onConfigChange({...instance.config, key})`. 배치 문서와 함께 이 기기 브라우저(`dashboard:layout`)에 저장되며 서버로 가지 않는다 | 시간표 학기, 식단 학사, 달력 보기 |
| 기기 사이에 공유해야 하는 자료 | 서버 리소스(SQLite)와 캐시. `config`에 두지 않는다 | 링크, 메모, 시간표 내용 |

`settings`에 필드를 추가하면 `lib/model.ts`의 `Settings`, `lib/cache.ts`의 기본값·파서(잘못된 값은 버림), `docs/data-model.md` 4절, `lib/cache.test.ts`를 같이 고친다. `config`에 비밀값을 넣지 않는다.

## 6. 스타일

- 위젯 본문 클래스는 `<type>-widget`, 하위는 `<type>-widget-*` (예: `links-widget-row`). 위젯 내부 규칙은 `web/src/widgets/widgets.css`, 카드 뼈대·간격 단계는 `web/src/styles/layout.css`, 대시보드 격자 항목·공통 버튼은 `web/src/dashboard/dashboard.css`다.
- 강조색: `dashboard.css`에 `.widget-frame[data-type='<type>'] { --widget-accent: #...; }` 한 줄. 없으면 기본 `#9fb4dc`(`layout.css`).
- 버튼은 기본 모양이 없다. 일반 버튼에는 `pill`을 명시하고(제출 `pill pill-primary`, `.actions`의 보조 `pill pill-quiet`), 독자 모양이 필요한 버튼은 클래스 없이 위젯 CSS로 꾸민다. 제외 선택자를 늘리지 않는다.
- 카드에 `backdrop-filter`를 쓰지 않는다(사진 배경 위에서 카드마다 GPU 비용, `firefox-profile` 분석 결과). 배경은 반투명 `--card-bg`(`layout.css`).
- 애니메이션은 `transform`·`opacity`만. `filter`·색 전환은 컴포지터 밖이라 매 프레임 다시 그린다.

## 7. 확인

- 캐시 없음 / 오래된 캐시 + 갱신 실패 / 저장 실패 / 렌더 예외 / 알 수 없는 `type` 각각의 화면.
- 좁은 화면(4열)에서 `minSize`가 맞는지.
- 검증은 `web-verify` skill. 화면은 개발 서버에서 직접 본다(`/api`는 실제 ser8 데이터라 저장 동작은 실제로 저장된다).
