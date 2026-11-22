import { type CSSProperties, useState } from 'react';
import type { WidgetInstance } from '../lib/model.ts';
import { Card } from '../widgets/Card.tsx';
import { findWidget } from '../widgets/registry.ts';
import { WidgetBoundary } from '../widgets/WidgetBoundary.tsx';

interface Props {
  widget: WidgetInstance;
  editing: boolean;
  /** Pixel size to draw at instead of filling the grid item (during a resize). */
  size?: CSSProperties;
  onRemove?: () => void;
  onConfigChange: (config: Record<string, unknown>) => void;
}

/** One dashboard grid item: the card shell around a registered widget. */
export function WidgetFrame({ widget, editing, size, onRemove, onConfigChange }: Props) {
  const definition = findWidget(widget.type);
  const Content = definition?.component;
  const title = definition?.title ?? widget.type;
  const [headerActionsTarget, setHeaderActionsTarget] = useState<HTMLDivElement | null>(null);

  return (
    <Card
      as="article"
      fill
      className="widget-frame"
      bodyClassName="widget-body"
      data-type={widget.type}
      style={size}
      aria-label={title}
      title={title}
      titleClassName={editing ? 'widget-handle' : undefined}
      actions={
        <>
          <div className="widget-header-actions" ref={setHeaderActionsTarget} />
          {editing && onRemove !== undefined && (
            <button type="button" className="pill pill-danger" onClick={onRemove}>
              삭제
            </button>
          )}
        </>
      }
    >
      {Content === undefined ? (
        <p role="status">
          지원되지 않는 위젯 종류(‘{widget.type}’)입니다. 저장된 배치에는 그대로 남아 있으며, 삭제할 수 있습니다.
        </p>
      ) : (
        <WidgetBoundary title={title}>
          <Content instance={widget} onConfigChange={onConfigChange} headerActionsTarget={headerActionsTarget} />
        </WidgetBoundary>
      )}
    </Card>
  );
}
