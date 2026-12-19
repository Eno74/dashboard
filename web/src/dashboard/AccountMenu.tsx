import type { Account } from '../lib/model.ts';

/** The account the server named for this device: its tailnet login. */
export function AccountMenu({ account }: { account: Account }) {
  return (
    <div className="dashboard-account">
      <span className="dashboard-account-email" title={account.email}>{account.email}</span>
    </div>
  );
}
