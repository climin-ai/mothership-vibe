"use client";

import { type ComponentProps, type ReactNode } from "react";
import { buttonVariants } from "@/components/ui/button";
import { Button as UiButton } from "@/components/ui/button";
import type { VariantProps } from "class-variance-authority";
import { cn } from "@/lib/utils";

// beui.dev/components/motion/button — adopted: the base primitive now
// delegates to the app's single `ui/button` (which already carries the
// spring-press tap feedback, all variants and DESIGN.md tokens), so there is
// exactly one button implementation. StatefulButton composes this base.

export type ButtonVariant = NonNullable<VariantProps<typeof buttonVariants>["variant"]>;
export type ButtonSize = NonNullable<VariantProps<typeof buttonVariants>["size"]>;

export type ButtonProps = ComponentProps<typeof UiButton>;

export const Button = UiButton;

export type ButtonLinkProps = ComponentProps<"a"> & { children?: ReactNode };

export function ButtonLink({ className, children, ...rest }: ButtonLinkProps) {
  return (
    <a className={cn(buttonVariants({ variant: "default" }), className)} {...rest}>
      {children}
    </a>
  );
}
