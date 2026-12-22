"use client";
// beui.dev/components/motion/switch

import { animate, motion, MotionConfig, useReducedMotion } from "motion/react";
import { useEffect, useId, useRef, useState } from "react";
import { useSound } from "@/lib/sound";
import { toggleOffSound, toggleOnSound } from "@/lib/sounds/toggle";
import { cn } from "@/lib/utils";

// Heavy, deliberate thumb - high mass keeps the travel weighty without wobble.
const THUMB_SPRING = { type: "spring", stiffness: 800, damping: 80, mass: 4 } as const;

export interface SwitchProps {
  /** Whether the switch is on. */
  checked: boolean;
  /** Called with the new state when the switch is toggled. */
  onCheckedChange: (checked: boolean) => void;
  /** Dims the switch and stops it from toggling. */
  disabled?: boolean;
  /** Visible text beside the switch, also its accessible name. */
  label?: string;
  /** Accessible name when there is no visible `label`. */
  ariaLabel?: string;
  /** Play a rising blip on, a falling one off. Off by default; a `SoundProvider` can mute it app-wide. */
  sound?: boolean;
  /** Classes merged onto the root element. */
  className?: string;
}

export function Switch({
  checked,
  onCheckedChange,
  disabled,
  label,
  ariaLabel,
  sound = false,
  className,
}: SwitchProps) {
  const id = useId();
  const playOn = useSound(toggleOnSound, { enabled: sound });
  const playOff = useSound(toggleOffSound, { enabled: sound });
  const thumbRef = useRef<HTMLDivElement>(null);
  const reduce = useReducedMotion();
  const [isPressed, setIsPressed] = useState(false);

  // Disabled shake feedback when pressed.
  useEffect(() => {
    if (!thumbRef.current || reduce) return;
    if (disabled && isPressed) {
      animate(
        thumbRef.current,
        { x: [0, -2, 2, -1, 0] },
        { delay: 0.2, duration: 0.6 },
      );
    }
  }, [disabled, isPressed, reduce]);

  const squish = !disabled && isPressed && !reduce;

  return (
    <MotionConfig transition={reduce ? { duration: 0 } : THUMB_SPRING}>
      <span className={cn("inline-flex items-center gap-3", className)}>
        <motion.button
          id={id}
          type="button"
          role="switch"
          aria-checked={checked}
          aria-label={ariaLabel}
          disabled={disabled}
          onClick={() => {
            if (disabled) return;
            if (checked) playOff();
            else playOn();
            onCheckedChange(!checked);
          }}
          onPointerDown={() => setIsPressed(true)}
          onPointerUp={() => setIsPressed(false)}
          onPointerLeave={() => setIsPressed(false)}
          initial={false}
          data-state={checked ? "checked" : "unchecked"}
          className={cn(
            "group peer inline-flex h-6 w-10 shrink-0 cursor-pointer items-center rounded-full px-1 transition-colors duration-150",
            "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
            "disabled:cursor-not-allowed disabled:opacity-60",
            checked ? "justify-end bg-primary hover:enabled:bg-primary-hover dark:bg-primary-text dark:hover:enabled:bg-foreground" : "justify-start bg-border-strong hover:enabled:bg-muted-foreground",
          )}
        >
          <motion.div
            ref={thumbRef}
            layout
            animate={{ scale: squish ? 0.9 : 1 }}
            className="pointer-events-none block size-4 rounded-full bg-primary-foreground dark:bg-background"
          />
        </motion.button>
        {label ? (
          <label htmlFor={id} className="cursor-pointer text-sm text-foreground">
            {label}
          </label>
        ) : null}
      </span>
    </MotionConfig>
  );
}
