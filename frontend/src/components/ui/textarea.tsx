import * as React from 'react';

import { cn } from '@/lib/utils';

function Textarea({ className, ...props }: React.ComponentProps<'textarea'>) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        'border-input bg-[var(--surface-input)] placeholder:text-[var(--subtle-foreground)] focus-visible:border-ring focus-visible:ring-ring/25 aria-invalid:ring-[var(--state-down)]/20 aria-invalid:border-[var(--state-down)] flex field-sizing-content min-h-16 w-full rounded-xl border px-2.5 py-2 text-[13px] transition-[color,border-color,box-shadow] outline-none focus-visible:ring-2 disabled:cursor-not-allowed disabled:opacity-45',
        className,
      )}
      {...props}
    />
  );
}

export { Textarea };
