import { useCallback, useEffect, useState } from 'react';
import { errorMessage } from '../widgets/SaveStatus.tsx';
import { getContestBriefs } from './api.ts';
import type { ContestBriefState } from './model.ts';

const BRIEF_REFRESH_MS = 60_000;

export interface ContestBriefs {
  /** Every requested contest (shared by all accounts), latest request first; null until the first load. */
  briefs: ContestBriefState[] | null;
  error: string | null;
  reload: () => Promise<void>;
}

/** The brief states, loaded on mount and every minute, so a stored brief shows up without reloading. */
export function useContestBriefs(): ContestBriefs {
  const [briefs, setBriefs] = useState<ContestBriefState[] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const reload = useCallback(async () => {
    try {
      setBriefs(await getContestBriefs());
      setError(null);
    } catch (err) {
      setError(errorMessage(err));
    }
  }, []);

  useEffect(() => {
    void reload();
    const timer = setInterval(() => void reload(), BRIEF_REFRESH_MS);
    return () => clearInterval(timer);
  }, [reload]);

  return { briefs, error, reload };
}
