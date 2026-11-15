import { useState } from 'react';
import { LinkEditor } from './LinkEditor.tsx';
import { LinkList } from './LinkList.tsx';

/** Shared link list on the dashboard; the editor opens on request and saves to the server. */
export function LinksWidget() {
  const [editing, setEditing] = useState(false);

  return (
    <div className="links-widget">
      {editing ? <LinkEditor /> : <LinkList />}
      <div className="actions">
        <button type="button" onClick={() => setEditing((current) => !current)}>
          {editing ? '편집 닫기' : '링크 편집'}
        </button>
      </div>
    </div>
  );
}
