import { useState } from 'react';
import type { Account } from '../lib/model.ts';
import { signOut } from '../lib/session.ts';
import { Toast } from '../widgets/SaveStatus.tsx';

export function AccountMenu({ account }: { account: Account }) {
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);

  async function handleSignOut(everywhere: boolean) {
    if (pending) return;
    setPending(true);
    setFailed(false);
    const signedOut = await signOut(everywhere);
    setFailed(!signedOut);
    setPending(false);
  }

  return (
    <div className="dashboard-account">
      <span className="dashboard-account-email" title={account.email}>{account.email}</span>
      <button type="button" className="pill pill-quiet" disabled={pending} onClick={() => void handleSignOut(false)}>
        로그아웃
      </button>
      <button
        type="button"
        className="pill pill-quiet"
        disabled={pending}
        title="이 계정으로 로그인한 모든 기기에서 로그아웃합니다"
        onClick={() => void handleSignOut(true)}
      >
        모든 기기
      </button>
      {failed && <Toast alert>로그아웃하지 못했습니다. 서버 연결을 확인하세요.</Toast>}
    </div>
  );
}
