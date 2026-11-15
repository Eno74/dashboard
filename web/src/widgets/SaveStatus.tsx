export type SaveState =
  | { kind: 'idle' }
  | { kind: 'saving' }
  | { kind: 'saved' }
  /** The server accepted the change, but re-fetching it into the cache failed. */
  | { kind: 'saved-not-refreshed' }
  | { kind: 'failed'; message: string };

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : '저장하지 못했습니다.';
}

/** Outcome of a server write. A failed write is never shown as saved. */
export function SaveMessage({ state }: { state: SaveState }) {
  switch (state.kind) {
    case 'saved':
      return <p role="status">서버에 저장했습니다.</p>;
    case 'saved-not-refreshed':
      return (
        <p role="status">
          서버에는 저장했지만 최신 자료를 다시 가져오지 못했습니다. 화면에는 방금 저장한 값이 보입니다.
        </p>
      );
    case 'failed':
      return <p role="alert">저장하지 못했습니다. 입력한 내용은 그대로 남아 있습니다. {state.message}</p>;
    default:
      return null;
  }
}
