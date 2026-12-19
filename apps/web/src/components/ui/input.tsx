import * as React from 'react';
import { Input as InputPrimitive } from '@ui-sdk/react/input';
import { cn } from 'cn';

function Input({ className, type, ...props }: React.ComponentProps<typeof InputPrimitive>) {
  return (
    <InputPrimitive
      type={type}
      className={cn(
        'h-9 w-full min-w-0 rounded-md border border-border-strong bg-background px-3 py-1 text-base transition-[color,box-shadow,background-color] hover:border-foreground file:inline-flex file:h-7 file:border-0 file:bg-transparent file:text-sm file:font-medium file:text-foreground placeholder:text-muted-foreground focus-visible:border-ring focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:border-border disabled:bg-sidebar disabled:text-muted-foreground aria-invalid:border-destructive aria-invalid:outline-2 aria-invalid:outline-offset-2 aria-invalid:outline-destructive md:text-sm',
        className,
      )}
      {...props}
    />
  );
}

export { Input };
