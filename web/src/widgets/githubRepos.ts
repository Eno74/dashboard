// The GitHub widget's repository list (config.repos) and its time labels.
import { GITHUB_MAX_REPOS, isGithubRepo } from '../github/api.ts';

/** Repositories in widget config; anything missing or malformed is an empty list (the widget starts empty). */
export function githubReposOf(config: Record<string, unknown>): readonly string[] {
  const value = config.repos;
  return Array.isArray(value) && value.length <= GITHUB_MAX_REPOS && value.every(isGithubRepo) ? value : [];
}

/**
 * Parses `owner/name` entries or github.com addresses, separated by commas, spaces or lines.
 * Repeats (ignoring case) are dropped. An empty text is an empty list.
 */
export function parseGithubRepos(text: string): { repos: string[] } | { error: string } {
  const repos: string[] = [];
  for (const part of text.split(/[\s,]+/)) {
    if (part === '') continue;
    const address = /^(?:https?:\/\/)?(?:www\.)?github\.com\/([^/?#]+)\/([^/?#]+)(?:[/?#].*)?$/i.exec(part);
    const repo = address === null ? part : `${address[1]}/${(address[2] ?? '').replace(/\.git$/i, '')}`;
    if (!isGithubRepo(repo)) return { error: `${part}: 저장소 형식이 올바르지 않습니다. (예: owner/name 또는 GitHub 주소)` };
    if (!repos.some((known) => known.toLowerCase() === repo.toLowerCase())) repos.push(repo);
  }
  if (repos.length > GITHUB_MAX_REPOS) return { error: `저장소는 ${GITHUB_MAX_REPOS}개까지 넣을 수 있습니다.` };
  return { repos };
}

/** "방금", "5분 전", "3시간 전", "2일 전", then the date (2026. 11. 3.); an unreadable time is empty. */
export function formatAgo(iso: string, now: number): string {
  const at = Date.parse(iso);
  if (Number.isNaN(at)) return '';
  const minutes = Math.floor((now - at) / 60_000);
  if (minutes < 1) return '방금';
  if (minutes < 60) return `${minutes}분 전`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}시간 전`;
  const days = Math.floor(hours / 24);
  if (days < 30) return `${days}일 전`;
  return new Date(at).toLocaleDateString('ko-KR');
}
