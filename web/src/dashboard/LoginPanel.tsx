import { LOGIN_PATH } from '../lib/api.ts';
import type { Session } from '../lib/session.ts';

export function LoginPanel({ session }: { session: Session }) {
  const message = session.kind === 'signedOut' || session.kind === 'offline' ? session.message : null;

  return (
    <article className="widget-frame dashboard-login" aria-label="로그인">
      <header className="widget-head">
        <h2>로그인</h2>
      </header>
      <div className="widget-body">
        {session.kind === 'checking' ? (
          <p role="status">로그인 상태를 확인하는 중입니다…</p>
        ) : (
          <>
            <p>Google 계정으로 로그인하면 이 계정의 할 일·메모·링크·시간표와 Google 캘린더 일정을 불러옵니다.</p>
            {message !== null && <p className="cache-error" role="alert">{message}</p>}
            <div className="actions">
              <a className="pill pill-primary" href={LOGIN_PATH}>Google 계정으로 로그인</a>
            </div>
          </>
        )}
      </div>
    </article>
  );
}
