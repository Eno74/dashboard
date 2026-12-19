// Chosen public GitHub repositories (internal/githubrepos, GET /api/github/repos).

export interface GithubRelease {
  tag: string;
  /** Empty when the release has no title. */
  name: string;
  /** https://github.com/… or empty. */
  url: string;
  /** RFC 3339. */
  publishedAt: string;
}

export interface GithubCommit {
  sha: string;
  /** First line of the commit message. */
  message: string;
  /** GitHub login, else the git author name. */
  author: string;
  /** https://github.com/… or empty. */
  url: string;
  /** Committer date, RFC 3339. */
  at: string;
}

export interface GithubRepoSummary {
  /** Full name as GitHub spells it. */
  name: string;
  url: string;
  description: string;
  /** Open issues without pull requests. */
  openIssues: number;
  openPulls: number;
  /** Latest published non-prerelease release; null when there is none. */
  release: GithubRelease | null;
  /** Up to 5, newest first. */
  commits: GithubCommit[];
}

export type GithubRepoError = '' | 'not_found' | 'rate_limited' | 'upstream';

/** One requested `owner/name`: its last good summary and the outcome of the server's latest fetch. */
export interface GithubRepoReport {
  repo: string;
  summary: GithubRepoSummary | null;
  /** Unix milliseconds of `summary`; 0 when it is null. */
  fetchedAt: number;
  error: GithubRepoError;
}
