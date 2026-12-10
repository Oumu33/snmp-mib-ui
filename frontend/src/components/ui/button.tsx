import * as React from 'react';
import { Slot } from '@radix-ui/react-slot';
import { cva, type VariantProps } from 'class-variance-authority';

import { cn } from '@/lib/utils';

const buttonVariants = cva(
  "inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-xl text-[13px] font-medium transition-colors duration-150 disabled:pointer-events-none disabled:opacity-45 [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4 shrink-0 [&_svg]:shrink-0 outline-none focus-visible:border-ring focus-visible:ring-ring/30 focus-visible:ring-2 cursor-pointer",
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground border border-primary shadow-[0_4px_12px_rgba(108,92,231,0.28)] hover:bg-[var(--primary-hover)]',
        destructive:
          'bg-[var(--state-down-bg)] text-[var(--state-down-text)] border border-[var(--state-down-border)] hover:bg-[var(--state-down)]/20',
        outline:
          'border border-[var(--border-strong)] bg-card text-[var(--accent-text)] hover:bg-accent hover:border-primary/50',
        secondary:
          'bg-secondary text-secondary-foreground border border-border hover:bg-[var(--surface-active)]',
        ghost: 'hover:bg-accent hover:text-accent-foreground',
        link: 'text-[var(--accent-text)] underline-offset-4 hover:underline',
      },
      size: {
        default: 'h-8 px-3.5 py-1.5 has-[>svg]:px-3',
        sm: 'h-7 rounded-lg gap-1.5 px-2.5 has-[>svg]:px-2 text-xs',
        lg: 'h-9 rounded-xl px-5 has-[>svg]:px-4',
        icon: 'size-8',
      },
    },
    defaultVariants: {
      variant: 'default',
      size: 'default',
    },
  },
);

function Button({
  className,
  variant,
  size,
  asChild = false,
  ...props
}: React.ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & {
    asChild?: boolean;
  }) {
  const Comp = asChild ? Slot : 'button';

  return (
    <Comp
      data-slot="button"
      className={cn(buttonVariants({ variant, size, className }))}
      {...props}
    />
  );
}

export { Button, buttonVariants };
