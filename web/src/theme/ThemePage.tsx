import { type CSSProperties, useEffect, useState } from 'react';
import { AccessPanel } from '../dashboard/AccessPanel.tsx';
import { DivePage } from '../layout/DivePage.tsx';
import { PageLayout } from '../layout/PageLayout.tsx';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { THEME_HASH } from '../lib/route.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useCached } from '../lib/useCached.ts';
import { Card } from '../widgets/Card.tsx';
import { errorMessage, SaveMessage, type SaveState } from '../widgets/SaveStatus.tsx';
import { putTheme } from './api.ts';
import type { Theme } from './model.ts';
import {
  AA_TEXT,
  AAA_TEXT,
  ACCENT_SWATCHES,
  DEFAULT_THEME,
  hsl,
  presetOf,
  previewTheme,
  sameTheme,
  THEME_PRESETS,
  themeTokens,
  toHex,
} from './theme.ts';

/** #/theme: presets and a small editor for the account's colours, previewed live on the whole page. */
export function ThemePage() {
  const { session, account } = useActiveAccount();
  return (
    <DivePage className="theme-page" bar={<h1>테마</h1>}>
      {account === null ? <AccessPanel session={session} /> : <ThemeEditor />}
    </DivePage>
  );
}

function ThemeEditor() {
  const saved = useCached(caches.theme).data ?? DEFAULT_THEME;
  const [draft, setDraft] = useState<Theme>(saved);
  const [base, setBase] = useState<Theme>(saved);
  const [save, setSave] = useState<SaveState>({ kind: 'idle' });
  // A saved theme that arrives while the page is open (first fetch, another device) replaces an untouched draft.
  if (!sameTheme(base, saved)) {
    setBase(saved);
    if (sameTheme(draft, base)) setDraft(saved);
  }

  // The whole page shows the draft; leaving the page returns to the saved theme.
  useEffect(() => {
    previewTheme(draft);
  }, [draft]);
  useEffect(() => () => previewTheme(null), []);

  const tokens = themeTokens(draft);
  const preset = presetOf(draft);
  const dirty = !sameTheme(draft, saved);
  const change = (next: Partial<Theme>) => setDraft((now) => ({ ...now, ...next }));

  async function store(theme: Theme) {
    setSave({ kind: 'saving' });
    try {
      await putTheme(theme);
    } catch (err) {
      setSave({ kind: 'failed', message: errorMessage(err) });
      return;
    }
    setSave({ kind: (await requestRefresh('theme')) ? 'saved' : 'saved-not-refreshed' });
  }

  const presets = (
    <Card title="프리셋" bodyClassName="theme-presets">
      {THEME_PRESETS.map((p) => {
        const look = themeTokens(p.theme);
        return (
          <button
            key={p.id}
            type="button"
            className="theme-preset"
            aria-pressed={preset === p.id}
            onClick={() => setDraft(p.theme)}
            style={{ '--preset-bg': look.vars['--bg'], '--preset-text': look.vars['--text'], '--preset-accent': look.accent } as CSSProperties}
          >
            <span className="theme-preset-swatch" aria-hidden="true">
              <span>가</span>
            </span>
            <span className="theme-preset-name">{p.name}</span>
            <span className="theme-preset-mode">{p.theme.mode === 'dark' ? '어둡게' : '밝게'}</span>
          </button>
        );
      })}
    </Card>
  );

  const editor = (
    <Card title="색 조절" meta={preset === null ? <span className="theme-custom">직접 고침</span> : undefined} bodyClassName="theme-editor">
      <fieldset className="theme-field">
        <legend>모드</legend>
        <div className="theme-segments">
          <label>
            <input type="radio" name="theme-mode" checked={draft.mode === 'dark'} onChange={() => change({ mode: 'dark' })} />
            어둡게
          </label>
          <label>
            <input type="radio" name="theme-mode" checked={draft.mode === 'light'} onChange={() => change({ mode: 'light' })} />
            밝게
          </label>
        </div>
      </fieldset>
      <fieldset className="theme-field">
        <legend>배경</legend>
        <div className="theme-segments">
          <label>
            <input
              type="radio"
              name="theme-background"
              checked={tokens.sky}
              disabled={draft.mode === 'light'}
              onChange={() => change({ background: 'sky' })}
            />
            밤하늘
          </label>
          <label>
            <input type="radio" name="theme-background" checked={!tokens.sky} onChange={() => change({ background: 'plain' })} />
            단색
          </label>
        </div>
        {draft.mode === 'light' && <p className="theme-note">밝은 모드는 단색 배경으로 보입니다.</p>}
      </fieldset>
      <label className="theme-field">
        <span className="theme-label">
          색조 <output>{draft.hue}°</output>
        </span>
        <input
          type="range"
          className="theme-hue"
          min={0}
          max={359}
          value={draft.hue}
          onChange={(event) => change({ hue: Number(event.target.value) })}
          style={{ '--hue-track': hueTrack(draft.mode) } as CSSProperties}
        />
      </label>
      <fieldset className="theme-field">
        <legend>강조색</legend>
        <div className="theme-swatches">
          {ACCENT_SWATCHES.map((color) => (
            <button
              key={color}
              type="button"
              className="theme-swatch"
              aria-label={`강조색 ${color}`}
              aria-pressed={draft.accent === color}
              style={{ '--swatch': color } as CSSProperties}
              onClick={() => change({ accent: color })}
            />
          ))}
          <label className="theme-custom-accent">
            <input type="color" value={draft.accent} onChange={(event) => change({ accent: event.target.value.toLowerCase() })} />
            직접 고르기
          </label>
        </div>
        {tokens.accent !== draft.accent && (
          <p className="theme-note">
            배경과의 대비를 맞추려고 <code>{draft.accent}</code> 대신 <code>{tokens.accent}</code>로 보입니다.
          </p>
        )}
      </fieldset>
      <label className="theme-field">
        <span className="theme-label">
          대비 <output>{draft.contrast === 0 ? '기본' : `+${draft.contrast}`}</output>
        </span>
        <input type="range" min={0} max={100} step={10} value={draft.contrast} onChange={(event) => change({ contrast: Number(event.target.value) })} />
        <span className="theme-range-ends" aria-hidden="true">
          <span>기본 (AA)</span>
          <span>최대 (AAA)</span>
        </span>
      </label>
      <div className="theme-actions">
        <button type="button" className="pill pill-primary" disabled={!dirty || save.kind === 'saving'} onClick={() => void store(draft)}>
          {save.kind === 'saving' ? '저장하는 중…' : '저장'}
        </button>
        <button type="button" className="pill" disabled={!dirty} onClick={() => setDraft(saved)}>
          되돌리기
        </button>
        <button type="button" className="pill pill-quiet" disabled={sameTheme(draft, DEFAULT_THEME)} onClick={() => setDraft(DEFAULT_THEME)}>
          기본값
        </button>
      </div>
      {dirty && <p className="theme-note">저장하지 않은 색은 이 화면을 나가면 사라집니다. 저장하면 이 계정의 모든 기기에 적용됩니다.</p>}
      <SaveMessage state={save} />
    </Card>
  );

  const preview = (
    <Card title="미리보기" bodyClassName="theme-preview">
      <p className="theme-preview-text">본문 글자는 이렇게 보입니다.</p>
      <p className="theme-preview-soft">보조 글자와 제목</p>
      <p className="theme-preview-muted">흐린 글자: 시간, 출처, 설명</p>
      <p>
        {/* This page's own address: following it changes nothing. */}
        <a href={THEME_HASH}>강조색 링크</a>
      </p>
      <div className="theme-preview-row">
        <span className="theme-chip" data-level="ok">정상</span>
        <span className="theme-chip" data-level="warn">주의</span>
        <span className="theme-chip" data-level="danger">문제</span>
      </div>
      <div className="theme-preview-row">
        <button type="button" className="pill pill-primary">기본 버튼</button>
        <button type="button" className="pill">버튼</button>
        <input type="text" aria-label="입력 예시" placeholder="입력 칸" />
      </div>
      <dl className="theme-ratios">
        <div>
          <dt>흐린 글자 대비</dt>
          <dd>{ratioText(tokens.mutedRatio, tokens.target)}</dd>
        </div>
        <div>
          <dt>강조색 대비</dt>
          <dd>{ratioText(tokens.accentRatio, tokens.target)}</dd>
        </div>
      </dl>
      <p className="theme-note">
        글자 대비는 항상 {AA_TEXT}:1(WCAG AA) 이상이고, 대비를 올리면 {AAA_TEXT}:1(AAA)까지 높아집니다.
      </p>
    </Card>
  );

  return <PageLayout page="theme" cards={{ presets, editor, preview }} />;
}

function ratioText(ratio: number, target: number): string {
  const level = ratio >= AAA_TEXT ? 'AAA' : ratio >= AA_TEXT ? 'AA' : '부족';
  return `${ratio.toFixed(1)}:1 · ${level} (목표 ${target.toFixed(1)}:1)`;
}

/** The hue slider's track: the background tint every 30°, as the mode shows it. */
function hueTrack(mode: Theme['mode']): string {
  const stops = Array.from({ length: 13 }, (_, i) => toHex(mode === 'dark' ? hsl(i * 30, 0.45, 0.3) : hsl(i * 30, 0.55, 0.8)));
  return `linear-gradient(90deg, ${stops.join(', ')})`;
}
