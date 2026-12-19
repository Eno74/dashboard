// GitHub repository summaries through this page's own server (/api/github/repos). The server holds
// the optional GitHub token and caches; the page never calls GitHub's API. Errors carry fixed text.
import { BAD_SHAPE, JSON_HEADERS, readJson, request } from '../lib/api.ts';
import { isNum, isRecord } from '../lib/guards.ts';
import type { GithubCommit, GithubRelease, GithubRepoReport, GithubRepoSummary } from './model.ts';

/** Repositories one request may name; the server accepts the same. */
export const GITHUB_MAX_REPOS = 10;

/** `owner/name` as the server accepts it. */
export function isGithubRepo(value: unknown): value is string {
  if (typeof value !== 'string') return false;
  const match = /^([A-Za-z0-9][A-Za-z0-9-]{0,38})\/([A-Za-z0-9._-]{1,100})$/.exec(value);
  return match !== null && match[2] !== '.' && match[2] !== '..';
}

const isWebUrl = (v: unknown): v is string => v === '' || (typeof v === 'string' && v.startsWith('https://github.com/'));

function isRelease(v: unknown): v is GithubRelease {
  return isRecord(v) && typeof v.tag === 'string' && typeof v.name === 'string' && isWebUrl(v.url) &&
    typeof v.publishedAt === 'string';
}

function isCommit(v: unknown): v is GithubCommit {
  return isRecord(v) && typeof v.sha === 'string' && typeof v.message === 'string' && typeof v.author === 'string' &&
    isWebUrl(v.url) && typeof v.at === 'string';
}

function isSummary(v: unknown): v is GithubRepoSummary {
  return isRecord(v) && typeof v.name === 'string' && isWebUrl(v.url) && typeof v.description === 'string' &&
    isNum(v.openIssues) && isNum(v.openPulls) && (v.release === null || isRelease(v.release)) &&
    Array.isArray(v.commits) && v.commits.every(isCommit);
}

function isReport(v: unknown): v is GithubRepoReport {
  return isRecord(v) && isGithubRepo(v.repo) && (v.summary === null || isSummary(v.summary)) && isNum(v.fetchedAt) &&
    (v.error === '' || v.error === 'not_found' || v.error === 'rate_limited' || v.error === 'upstream');
}

export function isGithubRepoReportList(v: unknown): v is GithubRepoReport[] {
  return Array.isArray(v) && v.every(isReport);
}

/** GET /api/github/repos in request order (repeats dropped by the server). */
export async function getGithubRepos(repos: readonly string[]): Promise<GithubRepoReport[]> {
  if (repos.length === 0 || repos.length > GITHUB_MAX_REPOS || !repos.every(isGithubRepo)) {
    throw new Error('저장소 목록이 올바르지 않습니다.');
  }
  const body = await readJson(await request(`/api/github/repos?repos=${encodeURIComponent(repos.join(','))}`, { headers: JSON_HEADERS }));
  if (!isGithubRepoReportList(body)) throw new Error(BAD_SHAPE);
  return body.map(({ repo, summary, fetchedAt, error }) => ({ repo, summary, fetchedAt, error }));
}
