import { useState } from 'react';
import type { Account } from '../lib/model.ts';
import { signOut } from '../lib/session.ts';
import { Toast } from '../widgets/SaveStatus.tsx';

export function AccountMenu({ account }: { account: Account }) {
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);

  async function handleSignOut() {
    if (pending) return;
    setPending(true);
    setFailed(false);
    const signedOut = await signOut();
    setFailed(!signedOut);
    setPending(false);
  }

  return (
    <div className="dashboard-account">
      <span className="dashboard-account-email" title={account.email}>{account.email}</span>
      <button type="button" className="pill pill-quiet dashboard-logout" disabled={pending} onClick={() => void handleSignOut()}>
        로그아웃
      </button>
      {failed && <Toast alert>로그아웃하지 못했습니다. 서버 연결을 확인하세요.</Toast>}
    </div>
  );
}
