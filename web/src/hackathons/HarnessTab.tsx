import { useCallback, useEffect, useRef, useState } from 'react';
import { PageLayout } from '../layout/PageLayout.tsx';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { formatTime } from '../widgets/CacheStatus.tsx';
import { Card, CardState } from '../widgets/Card.tsx';
import { useConfirm } from '../widgets/Popup.tsx';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { finalFileUrl, putAutoStart, putContestApproval, sendContestCommand } from './api.ts';
import { webUrl } from './briefText.ts';
import { hackathonDateText } from './hackathons.ts';
import {
  attentionItems, blockerCodes, finalFileFacts, finalFileFetchable, gatePassEntries, HARNESS_STALE_MS, harnessAgeText, harnessDday,
  harnessNextName, harnessRankText, harnessScoreText, harnessStateName, nextStep, progressEntries,
} from './harness.ts';
import type { ContestControl, HarnessAttention, HarnessAutoStart, HarnessEntry, HarnessStatus } from './model.ts';

const TICK_MS = 60_000;

/**
 * The server's pull state from the shared cache; the contests page keeps it refreshed (bootstrap.ts, about once a
 * minute) and reload reads it now.
 */
function useHarnessStatus() {
  const cached = useCached(caches.contestHarness);
  const [now, setNow] = useState(() => Date.now());
  // Ages and D-days move with the clock.
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), TICK_MS);
    return () => clearInterval(timer);
  }, []);
  const reload = useCallback(async () => {
    await requestRefresh('contestHarness');
  }, []);
  // undefined: not loaded yet.
  const status: HarnessStatus | undefined = cached.data ?? undefined;
  return { status, error: cached.error?.message ?? null, now, reload };
}

/** Where the snapshot came from and how old it is, the latest pull's failure, and the count of each state. */
function PullStatus({ status, error, now }: { status: HarnessStatus | undefined; error: string | null; now: number }) {
  const failed = error !== null && <p className="cache-error" role="status">하네스 자료를 불러오지 못했습니다. {error}</p>;
  if (status === undefined) return failed || <CardState kind="loading">하네스 자료를 불러오는 중…</CardState>;
  if (!status.enabled && status.snapshot === null) {
    return <CardState kind="empty">공모전 하네스 연동이 꺼져 있습니다. 서버에 DASHBOARD_CONTEST_EXPORT_* 설정이 필요합니다.</CardState>;
  }
  const snap = status.snapshot;
  const stale = status.pulledAt !== null && now - status.pulledAt > HARNESS_STALE_MS;
  return (
    <div className="hackathons-harness-status">
      {snap === null || status.pulledAt === null
        ? <p className="hackathons-sub">아직 받은 자료가 없습니다. 서버가 5분마다 받아 옵니다.</p>
        : (
          <p className={stale ? 'hackathons-notice' : undefined}>
            {formatTime(status.pulledAt)}에 받음 · {harnessAgeText(status.pulledAt, now)}
            <span className="hackathons-sub"> (하네스 작성 {formatTime(Date.parse(snap.generatedAt))})</span>
          </p>
        )}
      {!status.enabled && <p className="hackathons-notice">연동이 꺼져 있어 새 자료를 받지 않습니다. 마지막으로 받은 자료입니다.</p>}
      {status.error !== null && (
        <p className="hackathons-runner-warning" role="alert">
          마지막 받기 실패: <code className="hackathons-harness-code">{status.error}</code>
          {status.failingSince !== null && <> · {formatTime(status.failingSince)}부터</>}
          {snap !== null && ' — 마지막으로 받은 자료를 보입니다.'}
        </p>
      )}
      {snap !== null && Object.keys(snap.counts).length > 0 && (
        <p className="hackathons-briefs-counts">
          {Object.entries(snap.counts).map(([state, count]) => (
            <span key={state} className="hackathons-badge" data-harness-state={state}>{harnessStateName(state)} {count}</span>
          ))}
        </p>
      )}
      {failed}
    </div>
  );
}

/** Sends contest commands one at a time; a retry of the same command reuses its request id. */
function useContestCommand() {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState('');
  const pending = useRef(false);
  const retry = useRef({ key: '', uuid: '' });
  /** Resolves true when the server answered (with any code). */
  async function run(id: string, control: ContestControl, note: string): Promise<boolean> {
    if (pending.current) return false;
    pending.current = true;
    setBusy(true);
    const key = JSON.stringify([id, control, note]);
    if (retry.current.key !== key) retry.current = { key, uuid: crypto.randomUUID() };
    try {
      setResult(await sendContestCommand(id, control, note, retry.current.uuid));
      retry.current.key = '';
      return true;
    } catch (err) {
      setResult(errorMessage(err));
      return false;
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return { busy, result, run };
}

function CommandButtons({ id, controls }: { id: string; controls: ContestControl[] }) {
  const [selected, setSelected] = useState<ContestControl | null>(null);
  const [text, setText] = useState('');
  const [confirm, confirmDialog] = useConfirm();
  const { busy, result, run } = useContestCommand();
  async function send(control: ContestControl, note: string) {
    if (await run(id, control, note)) {
      setSelected(null);
      setText('');
    }
  }
  return <div>
    {controls.map((control) => <button type="button" className="pill" disabled={busy}
      key={control.action + (control.concept ?? '')} onClick={() => {
        if (['answer', 'approve_plan', 'approve_submit', 'skip'].includes(control.action)) {
          setSelected(control); setText('');
        } else if (control.action !== 'resume_all') {
          void send(control, '');
        } else {
          void confirm({ title: control.label, message: '새 작업 동결을 해제할까요?', confirmLabel: '해제' })
            .then((confirmed) => { if (confirmed) void send(control, ''); });
        }
      }}>{control.label}</button>)}
    {selected && <form onSubmit={(e) => { e.preventDefault(); void send(selected, text); }}>
      <label>{selected.label} 메시지<textarea required maxLength={4000} value={text}
        onChange={(e) => setText(e.target.value)} /></label>
      <button type="submit" className="pill" disabled={busy || !text.trim()}>보내기</button>
      <button type="button" className="pill" disabled={busy} onClick={() => setSelected(null)}>취소</button>
    </form>}
    <p role="status">{busy ? '처리 중…' : result}</p>
    {confirmDialog}
  </div>;
}

/** The note a skip from the 게이트 통과 section carries to the harness. */
const SKIP_NOTE = '사용자: 진행 탭에서 건너뜀';

/** The owner's auto-start switch, with the code that stopped it. */
function AutoStartSwitch({ autoStart, reload }: { autoStart: HarnessAutoStart; reload: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function toggle(enabled: boolean) {
    setBusy(true);
    setError('');
    try {
      await putAutoStart(enabled);
      await reload();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="hackathons-autostart">
      <label>
        <input type="checkbox" role="switch" aria-checked={autoStart.enabled} checked={autoStart.enabled} disabled={busy} onChange={(e) => void toggle(e.target.checked)} />
        {' '}자동 시작 {autoStart.enabled ? '켜짐' : '꺼짐'}
      </label>
      <p className="hackathons-sub">
        켜면 5분마다 자료를 받은 뒤, 배정·진행 중인 공모전이 없고 새 작업 동결이 해제되어 있으면 진행으로 고른 것 중 마감이 가장 가까운 하나를
        시작합니다. 마감 빠듯은 건너뜁니다. 끄면 진행으로 고른 줄마다 시작 버튼이 있습니다.
      </p>
      {autoStart.stoppedCode !== null && (
        <p className="hackathons-runner-warning" role="alert">
          자동 시작이 멈췄습니다: <code className="hackathons-harness-code">{autoStart.stoppedCode}</code>
          {autoStart.stoppedAt !== null && <> · {formatTime(autoStart.stoppedAt)}</>}. 확인한 뒤 다시 켜 주세요.
        </p>
      )}
      {error && <p className="cache-error" role="status">{error}</p>}
    </div>
  );
}

type GateChoice = 'run' | 'hold' | 'skip';

const GATE_CHOICES: readonly { value: GateChoice; label: string }[] = [
  { value: 'run', label: '진행' }, { value: 'hold', label: '보류' }, { value: 'skip', label: '건너뛰기' },
];

/** One gate-passed contest: its facts, and for the owner the 진행/보류/건너뛰기 choice and, with auto-start off, 시작. */
function GatePassRow({ entry, now, autoStart, reload }: {
  entry: HarnessEntry; now: number; autoStart: HarnessAutoStart | undefined; reload: () => Promise<void>;
}) {
  const [saving, setSaving] = useState(false);
  const [skipped, setSkipped] = useState(false);
  const [error, setError] = useState('');
  const [confirm, confirmDialog] = useConfirm();
  const command = useContestCommand();
  const title = entry.title || entry.id;
  const href = webUrl(entry.url);
  const busy = saving || command.busy;
  const choice: GateChoice = skipped ? 'skip' : entry.approved ? 'run' : 'hold';
  const dday = harnessDday(entry.deadline, now);

  async function choose(next: GateChoice) {
    if (next === choice) return;
    setError('');
    if (next === 'skip') {
      const message = `'${title}'을(를) 건너뛸까요? 하네스에 건너뛰기를 보내며 되돌릴 수 없습니다.`;
      if (!(await confirm({ title: '건너뛰기', message, confirmLabel: '건너뛰기', danger: true }))) return;
      if (await command.run(entry.id, { action: 'skip', label: '건너뛰기' }, SKIP_NOTE)) setSkipped(true);
      return;
    }
    setSaving(true);
    try {
      await putContestApproval(entry.id, next === 'run');
      await reload();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSaving(false);
    }
  }

  async function launch() {
    const message = `마감이 빠듯합니다 (${dday}, L${entry.level ?? '-'}). 그래도 시작할까요?`;
    if (entry.tight && !(await confirm({ title: '시작', message, confirmLabel: '시작' }))) return;
    void command.run(entry.id, { action: 'launch', label: '시작' }, '');
  }

  return (
    <li className="hackathons-gate-row">
      <div className="hackathons-card-top">
        <span className="hackathons-source">
          {entry.tight && <span className="hackathons-badge" data-tight="true">마감 빠듯</span>}{' '}{entry.id}
        </span>
        <span className="hackathons-deadline">{dday}</span>
      </div>
      <h3>{href === null ? title : <a href={href} target="_blank" rel="noopener noreferrer">{title}</a>}</h3>
      <dl className="hackathons-brief-facts">
        {entry.organizer && <><dt>주최</dt><dd>{entry.organizer}</dd></>}
        <dt>마감</dt>
        <dd>{entry.deadline === null ? '없음' : `${Number.isNaN(Date.parse(entry.deadline)) ? entry.deadline : hackathonDateText(entry.deadline)} (${dday})`}</dd>
        <dt>등급</dt><dd>{harnessRankText(entry)}{entry.type !== null && ` · ${entry.type}`}</dd>
      </dl>
      {entry.reasons.length > 0 && (
        <details>
          <summary className="hackathons-sub">통과 이유 {entry.reasons.length}개</summary>
          <ul className="hackathons-harness-list">{entry.reasons.map((reason) => <li key={reason}>{reason}</li>)}</ul>
        </details>
      )}
      {autoStart !== undefined && (
        <div className="hackathons-gate-actions">
          <fieldset className="hackathons-gate-choice" disabled={busy || skipped}>
            <legend className="hackathons-visually-hidden">{title} 진행 여부</legend>
            {GATE_CHOICES.map(({ value, label }) => (
              <label key={value}>
                <input type="radio" name={`gate-${entry.id}`} value={value} checked={choice === value} onChange={() => void choose(value)} />
                {' '}{label}
              </label>
            ))}
          </fieldset>
          {entry.approved && !skipped && (autoStart.enabled
            ? <span className="hackathons-sub">
              {autoStart.launchedId === entry.id && autoStart.launchedAt !== null
                ? `자동 시작 보냄 · ${formatTime(autoStart.launchedAt)}`
                : entry.tight ? '마감 빠듯이라 자동 시작에서 뺍니다' : '자동 시작 대기'}
            </span>
            : <button type="button" className="pill pill-primary" disabled={busy} onClick={() => void launch()}>시작</button>)}
        </div>
      )}
      {(command.busy || command.result || error) && (
        <p role="status" className={error ? 'cache-error' : 'hackathons-sub'}>{command.busy ? '처리 중…' : error || command.result}</p>
      )}
      {confirmDialog}
    </li>
  );
}

/** Every gate-passed contest; the owner also gets the auto-start switch and a choice per contest. */
function GatePassCard({ status, entries, now, reload }: {
  status: HarnessStatus | undefined; entries: HarnessEntry[]; now: number; reload: () => Promise<void>;
}) {
  if (status?.snapshot == null) return null;
  const autoStart = status.canCommand ? status.autoStart : undefined;
  return (
    <Card title={`게이트 통과 (${entries.length})`}>
      {autoStart !== undefined && <AutoStartSwitch autoStart={autoStart} reload={reload} />}
      {entries.length === 0
        ? <CardState kind="empty">게이트를 통과한 공모전이 없습니다.</CardState>
        : (
          <ul className="hackathons-gate-list">
            {entries.map((entry) => <GatePassRow key={entry.id} entry={entry} now={now} autoStart={autoStart} reload={reload} />)}
          </ul>
        )}
    </Card>
  );
}

/** Title as a link when the contest has an http(s) page (checked again here); every export text is rendered as text. */
function EntryTitle({ entry }: { entry: HarnessEntry }) {
  const href = webUrl(entry.url);
  const title = entry.title || entry.id;
  return <h2>{href === null ? title : <a href={href} target="_blank" rel="noopener noreferrer">{title}</a>}</h2>;
}

function EntryTop({ entry, now }: { entry: HarnessEntry; now: number }) {
  return (
    <div className="hackathons-card-top">
      <span className="hackathons-source">
        <span className="hackathons-badge" data-harness-state={entry.state}>{harnessStateName(entry.state)}</span>{' '}{entry.id}
      </span>
      <span className="hackathons-deadline">{harnessDday(entry.deadline, now)}</span>
    </div>
  );
}

function AttentionList({ items }: { items: HarnessAttention[] }) {
  return (
    <ul className="hackathons-harness-list" aria-label="확인할 것">
      {items.map((a) => {
        const codes = blockerCodes(a);
        return (
          <li key={`${a.code}\n${a.next ?? ''}`}>
            {codes.map((code) => <code key={code} className="hackathons-harness-code">{code}</code>)}
            {a.next !== null && <>{codes.length > 0 ? ' → ' : '다음: '}{harnessNextName(a.next)}</>}
          </li>
        );
      })}
    </ul>
  );
}

/** The session's latest reply, folded: plain text, never markup or links (an agent wrote it). */
function LastReply({ entry }: { entry: HarnessEntry }) {
  const reply = entry.lastReply;
  if (reply === undefined) return null;
  const at = Date.parse(reply.at);
  return (
    <details className="hackathons-reply">
      <summary>세션 답변{!Number.isNaN(at) && <span className="hackathons-sub"> · {formatTime(at)}</span>}</summary>
      <p className="hackathons-reply-text">{reply.text}</p>
    </details>
  );
}

/**
 * The final, signed PDFs of a contest waiting for the submit approval (owner only): each a download fetched from the
 * harness for that click. Names are an agent's text, shown as text; the file is saved, not opened in the page.
 */
function FinalFiles({ entry }: { entry: HarnessEntry }) {
  const files = entry.finalFiles;
  if (files === undefined || files.length === 0) return null;
  return (
    <>
      <p className="hackathons-sub">최종 PDF {files.length}개{entry.submitApproved && ' · 제출 승인됨: 직접 접수하세요'}</p>
      <ul className="hackathons-harness-list" aria-label="최종 PDF">
        {files.map((file) => {
          const facts = finalFileFacts(file);
          return (
            <li key={`${file.sha256}\n${file.name}`}>
              {finalFileFetchable(file)
                ? <a href={finalFileUrl(entry.id, file)} download>{file.name}</a>
                : <span>{file.name}</span>}
              {facts && <span className="hackathons-sub"> · {facts}</span>}
              {!finalFileFetchable(file) && <span className="hackathons-sub"> · 받을 수 없음</span>}
            </li>
          );
        })}
      </ul>
    </>
  );
}

/**
 * Progress tab (#/hackathons/progress): the contest harness's contests under way, soonest deadline first, with level,
 * latest score and the next step; then the gate-passed ones, which the owner chooses to run.
 */
export function HarnessProgressLayout() {
  const { status, error, now, reload } = useHarnessStatus();
  const snap = status?.snapshot ?? null;
  const entries = snap === null ? [] : progressEntries(snap);
  const passed = snap === null ? [] : gatePassEntries(snap);
  return (
    <PageLayout
      page="hackathonsProgress"
      cards={{
        status: (
          <Card title="공모전 하네스" meta={snap !== null && <span className="hackathons-sub">진행 {entries.length}개</span>}>
            {status && <p>새 작업 동결 · {status.newWorkFrozen == null ? '확인 전' : status.newWorkFrozen ? '동결 중' : '해제'}</p>}
            {status?.canCommand && <>
              <CommandButtons id="all" controls={[{ action: 'gate', label: '게이트 돌리기' }]} />
              <CommandButtons id="all" controls={[{ action: 'stop_all', label: '전부 정지' }]} />
              <CommandButtons id="all" controls={[{ action: 'resume_all', label: '동결 해제' }]} />
            </>}
            <PullStatus status={status} error={error} now={now} />
          </Card>
        ),
        entries: (
          <>
            {snap !== null && entries.length === 0 && <Card><CardState kind="empty">배정됐거나 진행 중인 공모전이 없습니다.</CardState></Card>}
            <div className="hackathons-cards">
              {snap !== null && entries.map((entry) => {
                const next = nextStep(snap, entry.id);
                const score = harnessScoreText(entry.latestScore);
                return (
                  <article className="card hackathons-card" key={entry.id}>
                    <EntryTop entry={entry} now={now} />
                    <EntryTitle entry={entry} />
                    {entry.organizer && <p className="hackathons-host">주최 {entry.organizer}</p>}
                    <dl className="hackathons-brief-facts">
                      <dt>마감</dt>
                      <dd>{entry.deadline === null ? '없음' : Number.isNaN(Date.parse(entry.deadline)) ? entry.deadline : hackathonDateText(entry.deadline)}</dd>
                      <dt>등급</dt><dd>{harnessRankText(entry)}{entry.type !== null && ` · ${entry.type}`}</dd>
                      {score && <><dt>점수</dt><dd>{score}</dd></>}
                      {next !== null && <><dt>다음</dt><dd>{next}</dd></>}
                      {entry.since !== null && <><dt>상태 시작</dt><dd>{formatTime(entry.since)}</dd></>}
                    </dl>
                    <LastReply entry={entry} />
                    {status?.canCommand && entry.state === 'running' && <CommandButtons id={entry.id} controls={[{ action: 'stop', label: '중지' }]} />}
                  </article>
                );
              })}
            </div>
          </>
        ),
        gatePass: <GatePassCard status={status} entries={passed} now={now} reload={reload} />,
      }}
    />
  );
}

/**
 * Attention tab (#/hackathons/attention): contests waiting for the owner (submission approval, plan review, questions
 * on hold) and every attention code the harness raised.
 */
export function HarnessAttentionLayout() {
  const { status, error, now } = useHarnessStatus();
  const snap = status?.snapshot ?? null;
  const items = snap === null ? [] : attentionItems(snap);
  return (
    <PageLayout
      page="hackathonsAttention"
      cards={{
        status: (
          <Card title="확인 필요" meta={snap !== null && <span className="hackathons-sub">{items.length}개</span>}>
            <PullStatus status={status} error={error} now={now} />
          </Card>
        ),
        items: (
          <>
            {snap !== null && items.length === 0 && <Card><CardState kind="empty">확인할 것이 없습니다.</CardState></Card>}
            <div className="hackathons-cards">
              {items.map(({ id, entry, attention }) => (
                <article className="card hackathons-card" key={id}>
                  {entry === null ? (
                    <div className="hackathons-card-top"><span className="hackathons-source">{id}</span></div>
                  ) : (
                    <>
                      <EntryTop entry={entry} now={now} />
                      <EntryTitle entry={entry} />
                      {entry.state === 'awaiting_approval' && harnessScoreText(entry.latestScore) && (
                        <p className="hackathons-sub">점수 {harnessScoreText(entry.latestScore)}</p>
                      )}
                      {entry.questions.length > 0 && (
                        <ul className="hackathons-harness-list" aria-label="질문">
                          {entry.questions.map((question) => <li key={question}>{question}</li>)}
                        </ul>
                      )}
                      {entry.state === 'hold' && entry.reasons.length > 0 && (
                        <p className="hackathons-sub">이유: {entry.reasons.join(' · ')}</p>
                      )}
                      <LastReply entry={entry} />
                      <FinalFiles entry={entry} />
                    </>
                  )}
                  {attention.length > 0 && <AttentionList items={attention} />}
                  {status?.canCommand && <CommandButtons id={id} controls={entry?.controls ?? [{ action: 'answer', label: '답하기' }]} />}
                </article>
              ))}
            </div>
          </>
        ),
      }}
    />
  );
}
