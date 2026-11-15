import type { WidgetInstance } from '../lib/model.ts';

/** Props every widget component receives from the dashboard. */
export interface WidgetProps {
  instance: WidgetInstance;
  /** Replaces this widget's config; the dashboard saves the layout document. */
  onConfigChange: (config: Record<string, unknown>) => void;
  /** Portal destination for controls beside the widget title. */
  headerActionsTarget?: HTMLElement | null;
}
