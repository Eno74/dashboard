import type { Account } from '../lib/model.ts';
import { THEME_HASH } from '../lib/route.ts';

/** The account the server named for this device (its tailnet login), and the way to its colour theme. */
export function AccountMenu({ account }: { account: Account }) {
  return (
    <div className="dashboard-account">
      <span className="dashboard-account-email" title={account.email}>{account.email}</span>
      <a className="dashboard-theme" href={THEME_HASH} title="테마">
        <span className="sr-only">테마</span>
        <svg
          viewBox="0 0 24 24"
          width="18"
          height="18"
          aria-hidden="true"
          fill="none"
          stroke="currentColor"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="M12 3a9 9 0 1 0 0 18c1.1 0 1.6-.8 1.6-1.6 0-.9-.6-1.3-.6-2.1 0-.9.7-1.6 1.6-1.6H17a4 4 0 0 0 4-4c0-4.7-4-8.7-9-8.7z" />
          <circle cx="7.5" cy="11" r="1" />
          <circle cx="10.5" cy="7.2" r="1" />
          <circle cx="15" cy="7.5" r="1" />
        </svg>
      </a>
    </div>
  );
}
