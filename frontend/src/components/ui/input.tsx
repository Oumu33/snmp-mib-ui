import * as React from 'react';

import { cn } from '@/lib/utils';

function Input({ className, type, ...props }: React.ComponentProps<'input'>) {
  return (
    <input
      type={type}
      data-slot="input"
      className={cn(
        'file:text-foreground placeholder:text-[var(--subtle-foreground)] selection:bg-primary selection:text-primary-foreground border-input bg-[var(--surface-input)] flex h-8 w-full min-w-0 rounded-xl border px-2.5 py-1 text-[13px] transition-[color,border-color,box-shadow] outline-none file:inline-flex file:h-6 file:border-0 file:bg-transparent file:text-xs file:font-medium disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-45',
        'focus-visible:border-ring focus-visible:ring-ring/25 focus-visible:ring-2',
        'aria-invalid:ring-[var(--state-down)]/20 aria-invalid:border-[var(--state-down)]',
        className,
      )}
      {...props}
    />
  );
}

export { Input };
