import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';

import { cn } from '@/lib/utils';

const alertVariants = cva(
  'relative w-full rounded-2xl border px-4 py-2.5 text-[13px] grid has-[>svg]:grid-cols-[calc(var(--spacing)*4)_1fr] grid-cols-[0_1fr] has-[>svg]:gap-x-3 gap-y-0.5 items-start [&>svg]:size-4 [&>svg]:translate-y-0.5 [&>svg]:text-current',
  {
    variants: {
      variant: {
        default: 'bg-card border-border text-card-foreground',
        destructive:
          'text-[var(--state-down-text)] bg-[var(--state-down-bg)] border-[var(--state-down-border)] [&>svg]:text-current *:data-[slot=alert-description]:text-[var(--state-down-text)]/90',
        success:
          'text-[var(--state-ok-text)] bg-[var(--state-ok-bg)] border-[var(--state-ok-border)] [&>svg]:text-current *:data-[slot=alert-description]:text-[var(--state-ok-text)]/90',
        warning:
          'text-[var(--state-warn-text)] bg-[var(--state-warn-bg)] border-[var(--state-warn-border)] [&>svg]:text-current *:data-[slot=alert-description]:text-[var(--state-warn-text)]/90',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
);

function Alert({
  className,
  variant,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof alertVariants>) {
  return (
    <div
      data-slot="alert"
      role="alert"
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  );
}

function AlertTitle({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-title"
      className={cn('col-start-2 line-clamp-1 min-h-4 font-medium tracking-tight', className)}
      {...props}
    />
  );
}

function AlertDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-description"
      className={cn(
        'text-muted-foreground col-start-2 grid justify-items-start gap-1 text-sm [&_p]:leading-relaxed',
        className,
      )}
      {...props}
    />
  );
}

export { Alert, AlertTitle, AlertDescription };
