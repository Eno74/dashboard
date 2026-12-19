// "Show more" for long widget lists: a widget shows the first rows of a list and the rest on request.
// Which lists are open is kept per widget in `config.showAll` (list names), with the layout on this device.

/** Whether the widget shows the whole of `list`. */
export function showsAll(config: Record<string, unknown>, list: string): boolean {
  return Array.isArray(config.showAll) && config.showAll.includes(list);
}

/** The config with `list` opened or shortened; malformed and repeated names are dropped and an empty set removes the key. */
export function setShowsAll(config: Record<string, unknown>, list: string, all: boolean): Record<string, unknown> {
  const { showAll, ...rest } = config;
  const kept = new Set((Array.isArray(showAll) ? showAll : []).filter((name): name is string => typeof name === 'string'));
  if (all) kept.add(list);
  else kept.delete(list);
  const next = [...kept];
  return next.length === 0 ? rest : { ...rest, showAll: next };
}

interface Props {
  /** Rows in the whole list. */
  total: number;
  /** Rows shown while shortened. */
  limit: number;
  expanded: boolean;
  onToggle: () => void;
}

/** The toggle under a list; nothing when the list fits in `limit`. */
export function ShowMore({ total, limit, expanded, onToggle }: Props) {
  if (total <= limit) return null;
  return (
    <button type="button" className="widget-show-more" aria-expanded={expanded} onClick={onToggle}>
      {expanded ? '접기' : `더 보기 (${total - limit}개)`}
    </button>
  );
}
