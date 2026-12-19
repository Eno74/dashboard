import type { Session } from '../lib/session.ts';
import { Card } from '../widgets/Card.tsx';

/** Shown in place of account data while the server has not named this device's account. */
export function AccessPanel({ session }: { session: Session }) {
  return (
    <Card as="article" className="dashboard-access" bodyClassName="widget-body" title="접속 확인">
      {session.kind === 'denied' ? (
        <p className="cache-error" role="alert">
          이 기기의 Tailscale 계정은 이 대시보드를 쓸 수 없습니다. 서버의 <code>DASHBOARD_TAILNET_LOGINS</code>에 있는 계정의 기기로 여세요.
        </p>
      ) : session.kind === 'offline' ? (
        <p className="cache-error" role="alert">{session.message}</p>
      ) : (
        <p role="status">접속 계정을 확인하는 중입니다…</p>
      )}
    </Card>
  );
}
