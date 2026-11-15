import { Component, type ReactNode } from 'react';

interface Props {
  title: string;
  children: ReactNode;
}

interface State {
  failed: boolean;
}

/**
 * Isolates a rendering exception to one widget. The saved layout document is
 * not touched, so the widget returns once the cause is gone or on retry.
 */
export class WidgetBoundary extends Component<Props, State> {
  override state: State = { failed: false };

  static getDerivedStateFromError(): State {
    return { failed: true };
  }

  override render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div role="alert" className="widget-error">
        <p>{this.props.title} 위젯을 표시하지 못했습니다. 저장된 배치와 다른 위젯은 그대로입니다.</p>
        <button type="button" className="pill" onClick={() => this.setState({ failed: false })}>
          다시 시도
        </button>
      </div>
    );
  }
}
