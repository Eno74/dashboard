import { type DragEvent, useRef, useState } from 'react';
import { LinkIcon } from './LinkIcon.tsx';
import { firstImage } from './linkIconImage.ts';

interface Props {
  url: string;
  title: string;
  /** Custom icon data: URL; '' or undefined shows the site's favicon. */
  icon: string | undefined;
  disabled: boolean;
  /** Message of the last image that could not be used, or null. */
  problem: string | null;
  /** An image to turn into the icon, or undefined for a non-image file. */
  onImage: (file: File | undefined) => void;
  onReset: () => void;
}

/**
 * Icon part of the link form: a preview button that opens a file picker and
 * takes dropped images (Ctrl+V is handled by the whole form, so pasting works
 * with this button or any field focused), and a way back to the site's favicon.
 */
export function LinkIconField({ url, title, icon, disabled, problem, onImage, onReset }: Props) {
  const [over, setOver] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);

  function onDragOver(event: DragEvent<HTMLElement>) {
    if (disabled || !event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
    setOver(true);
  }

  function onDrop(event: DragEvent<HTMLElement>) {
    setOver(false);
    if (disabled || !event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    onImage(firstImage(event.dataTransfer.files));
  }

  return (
    <fieldset className="links-widget-icon" disabled={disabled}>
      <legend>아이콘</legend>
      <button
        type="button"
        className={over ? 'links-widget-icon-drop is-over' : 'links-widget-icon-drop'}
        onClick={() => fileRef.current?.click()}
        onDragOver={onDragOver}
        onDragLeave={() => setOver(false)}
        onDrop={onDrop}
      >
        <LinkIcon key={`${url} ${icon ?? ''}`} url={url} title={title} icon={icon} />
        <span>
          <strong>{icon ? '직접 고른 아이콘' : '사이트 아이콘'}</strong>
          눌러서 파일 선택, 이미지 붙여넣기(Ctrl+V)·끌어놓기
        </span>
      </button>
      <input
        ref={fileRef}
        type="file"
        hidden
        accept="image/png,image/jpeg,image/webp,image/gif,image/x-icon,image/vnd.microsoft.icon,image/bmp"
        onChange={(event) => {
          const file = event.target.files?.[0];
          event.target.value = '';
          if (file !== undefined) onImage(file);
        }}
      />
      <button type="button" className="pill pill-quiet" disabled={!icon} onClick={onReset}>
        자동으로 되돌리기
      </button>
      {problem !== null && <p className="cache-error" role="alert">{problem}</p>}
    </fieldset>
  );
}
