import { Component, type ReactNode } from 'react';

// RenderGuard 渲染保险丝：单个产物/卡片渲染异常时只塌这一块并把错误原文
// 亮在原地（消息＋组件栈前几行），不再整页白屏连带向导状态全丢
// （2026-12-06 telegraf 生成白屏实测教训：无边界时一处渲染异常卸载整棵树）。
interface Props {
  label: string;
  children: ReactNode;
}

interface State {
  error: Error | null;
  stack: string;
}

export class RenderGuard extends Component<Props, State> {
  state: State = { error: null, stack: '' };

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error };
  }

  componentDidCatch(_error: Error, info: { componentStack?: string | null }) {
    this.setState({ stack: (info.componentStack ?? '').split('\n').slice(0, 8).join('\n') });
  }

  render() {
    if (this.state.error) {
      return (
        <div className="rounded-xl border border-[var(--state-down-border)] bg-[var(--state-down-bg)] p-3">
          <p className="text-sm font-medium text-[var(--state-down-text)]">
            {this.props.label}: {this.state.error.message}
          </p>
          {this.state.stack && (
            <pre className="text-muted-foreground mt-1 max-h-[120px] overflow-auto text-xs">{this.state.stack}</pre>
          )}
        </div>
      );
    }
    return this.props.children;
  }
}
