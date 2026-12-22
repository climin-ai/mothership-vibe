"use client";
// beui.dev/components/motion/select/default

import { Check, ChevronDown } from "@neaticons/react";
import {
  AnimatePresence,
  animate,
  type MotionValue,
  motion,
  useMotionValue,
  useMotionValueEvent,
  useReducedMotion,
  useTransform,
  type Variants,
} from "motion/react";
import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { MENU_ITEM_CLASS, MenuItemHighlight } from "@/components/motion/menu/menu-item-highlight";
import { EASE_OUT } from "@/lib/ease";
import { type DismissReason, useDismiss } from "@/lib/hooks/use-dismiss";
import { type ListboxRow, useListbox } from "@/lib/hooks/use-listbox";
import { useSound } from "@/lib/sound";
import { closeSound } from "@/lib/sounds/close";
import { openSound } from "@/lib/sounds/open";
import { selectSound } from "@/lib/sounds/select";
import { cn } from "@/lib/utils";

// One clock for the panel and chevron.
const UNFOLD_SPRING = {
  type: "spring",
  visualDuration: 0.2,
  bounce: 0.12,
} as const;
// Exits are faster than entrances: the panel folds back on a short ease.
const UNFOLD_EXIT = { duration: 0.15, ease: EASE_OUT } as const;
// Opened or closed from the keyboard: no motion at all.
const INSTANT = { duration: 0 } as const;
// The trigger's label rolls when the value changes: the old one rises out,
// faster than the new one rises in, with a 2px blur that hides the overlap.
const LABEL_IN = { duration: 0.18, ease: EASE_OUT } as const;
const LABEL_OUT = { duration: 0.12, ease: EASE_OUT } as const;
const GAP = 4;

// `custom` is the instant flag: rows of a list opened from the keyboard are
// simply there, like the panel around them.
const ITEM_VARIANTS: Variants = {
  // A shared short reveal keeps late rows in long, scrolled lists ready with
  // the surface. Per-index staggering can delay visible rows by over a second.
  hidden: (instant = false) => ({
    opacity: 0,
    y: -4,
    transition: instant ? INSTANT : { duration: 0.08, ease: EASE_OUT },
  }),
  show: (instant = false) => ({
    opacity: 1,
    y: 0,
    transition: instant ? INSTANT : { duration: 0.12, ease: EASE_OUT },
  }),
};

type Placement = "bottom" | "top";

interface SelectContextValue {
  value: string | undefined;
  open: boolean;
  /** `instant` skips the unfold: the keyboard asked for it. */
  setOpen: (open: boolean, quiet?: boolean, instant?: boolean) => void;
  select: (value: string, instant?: boolean) => void;
  register: (value: string, label: string, disabled: boolean) => void;
  unregister: (value: string) => void;
  labelFor: (value: string | undefined) => string | undefined;
  rows: ListboxRow[];
  /** Closes the panel; focus inside it returns to the trigger. */
  close: (quiet?: boolean, instant?: boolean) => void;
  /** Whether the latest open or close skips its animation. */
  instant: boolean;
  reduce: boolean;
  progress: MotionValue<number>;
  triggerId: string;
  listId: string;
  disabled: boolean;
  placement: Placement;
  setPlacement: (p: Placement) => void;
}

const SelectContext = createContext<SelectContextValue | null>(null);
// The active option (resolved during render by the content), whether its
// highlight glides (after the pointer) or jumps (after a key), and how a
// pointer resting on an option makes it the active one.
interface ActiveOption {
  activeId: string | undefined;
  glide: boolean;
  setActive: (id: string) => void;
}
const ActiveOptionContext = createContext<ActiveOption>({
  activeId: undefined,
  glide: true,
  setActive: () => {},
});

function useSelectContext(component: string) {
  const ctx = useContext(SelectContext);
  if (!ctx) throw new Error(`${component} must be used within <Select>`);
  return ctx;
}

export interface SelectProps {
  /** The selected value, for controlled use. */
  value?: string;
  /** The initial value when uncontrolled. */
  defaultValue?: string;
  /** Called with the new value when an option is picked. */
  onValueChange?: (value: string) => void;
  /**
   * Controlled open state of the panel. A layout that stacks selects can hold
   * this to keep exactly one panel open - the panel is absolutely positioned
   * inside its field, so two open at once paint over each other's options.
   */
  open?: boolean;
  /** Uncontrolled initial open state. Default false. */
  defaultOpen?: boolean;
  /**
   * Fires whenever the panel opens or closes. The panel is absolutely
   * positioned inside the field, so a layout that stacks selects has to know
   * which one is open to paint it above its neighbours.
   */
  onOpenChange?: (open: boolean) => void;
  /** Disables the trigger so the panel cannot open. Default: false */
  disabled?: boolean;
  /** Play open and close swishes and a select on a pick. Off by default; a `SoundProvider` can mute it app-wide. */
  sound?: boolean;
  /** Classes merged onto the root element. */
  className?: string;
  children: ReactNode;
}

export function Select({
  value,
  defaultValue,
  onValueChange,
  open: openProp,
  defaultOpen = false,
  onOpenChange,
  disabled = false,
  sound = false,
  className,
  children,
}: SelectProps) {
  const reduce = useReducedMotion() ?? false;
  const baseId = useId();
  const rootRef = useRef<HTMLDivElement>(null);
  const [internalOpen, setInternalOpen] = useState(defaultOpen);
  const [internal, setInternal] = useState(defaultValue);
  const [labels, setLabels] = useState<
    Map<string, { label: string; disabled: boolean }>
  >(new Map());
  const [placement, setPlacement] = useState<Placement>("bottom");
  const [instant, setInstant] = useState(false);
  const [pointerFocusTarget, setPointerFocusTarget] = useState<HTMLElement | null>(null);

  const controlled = value !== undefined;
  const current = controlled ? value : internal;
  const openControlled = openProp !== undefined;
  const open = openControlled ? openProp : internalOpen;
  const progress = useMotionValue(open ? 1 : 0);

  const playOpen = useSound(openSound, { enabled: sound });
  const playClose = useSound(closeSound, { enabled: sound });
  const playSelect = useSound(selectSound, { enabled: sound });

  // `quiet` skips the close sweep when a pick already made its own sound.
  const setOpen = useCallback(
    (next: boolean, quiet = false, now = false) => {
      if (next !== open) {
        if (!quiet) {
          if (next) playOpen();
          else playClose();
        }
        setInstant(now);
      }
      if (!openControlled) setInternalOpen(next);
      onOpenChange?.(next);
    },
    [onOpenChange, openControlled, open, playOpen, playClose],
  );

  // A pending hover update can focus an option before the close commits.
  // Restore focus in the commit so that update cannot steal it back.
  useLayoutEffect(() => {
    if (!pointerFocusTarget) return;
    const active = document.activeElement;
    if (
      rootRef.current?.contains(pointerFocusTarget) &&
      (active === document.body || rootRef.current.contains(active))
    )
      pointerFocusTarget.focus({ preventScroll: true });
    setPointerFocusTarget(null);
  }, [pointerFocusTarget]);

  // The panel turns inert as it closes, which can drop focus on the page body.
  // Keyboard closes restore focus synchronously so Tab can continue from it.
  const close = useCallback(
    (quiet = false, now = false, pointerPick = false) => {
      const trigger = document.getElementById(`${baseId}-trigger`);
      if (
        trigger &&
        rootRef.current?.contains(document.activeElement) &&
        document.activeElement !== trigger
      ) {
        if (pointerPick) setPointerFocusTarget(trigger);
        else trigger.focus();
      }
      setOpen(false, quiet, now);
    },
    [baseId, setOpen],
  );

  const select = useCallback(
    (next: string, fromKeyboard = false) => {
      playSelect();
      if (!controlled) setInternal(next);
      onValueChange?.(next);
      close(true, fromKeyboard, !fromKeyboard);
    },
    [controlled, onValueChange, close, playSelect],
  );

  const register = useCallback((v: string, label: string, disabled: boolean) => {
    setLabels((m) => {
      const entry = m.get(v);
      if (entry?.label === label && entry.disabled === disabled) return m;
      return new Map(m).set(v, { label, disabled });
    });
  }, []);
  const unregister = useCallback((v: string) => {
    setLabels((m) => {
      if (!m.has(v)) return m;
      const next = new Map(m);
      next.delete(v);
      return next;
    });
  }, []);

  // Reduced motion has no travel, so the progress only carries a short fade.
  useEffect(() => {
    const animation = animate(
      progress,
      open ? 1 : 0,
      instant ? INSTANT : reduce ? { duration: 0.12 } : open ? UNFOLD_SPRING : UNFOLD_EXIT,
    );
    return () => animation.stop();
  }, [open, progress, reduce, instant]);

  // Escape hands focus back to the trigger and closes at once; an outside
  // press leaves focus where the press put it and folds the panel away.
  const dismiss = useCallback(
    (reason: DismissReason) => (reason === "escape" ? close(false, true) : setOpen(false)),
    [close, setOpen],
  );
  useDismiss(open, dismiss, rootRef);

  const rows = useMemo(
    () =>
      Array.from(labels, ([id, entry]) => ({
        id,
        label: entry.label,
        disabled: entry.disabled,
      })),
    [labels],
  );

  const ctx = useMemo<SelectContextValue>(
    () => ({
      value: current,
      open,
      setOpen,
      select,
      register,
      unregister,
      labelFor: (v) => (v === undefined ? undefined : labels.get(v)?.label),
      rows,
      close,
      instant,
      reduce,
      progress,
      triggerId: `${baseId}-trigger`,
      listId: `${baseId}-list`,
      disabled,
      placement,
      setPlacement,
    }),
    [
      current,
      open,
      setOpen,
      select,
      register,
      unregister,
      labels,
      rows,
      close,
      instant,
      reduce,
      progress,
      baseId,
      disabled,
      placement,
    ],
  );

  return (
    <SelectContext.Provider value={ctx}>
      <div ref={rootRef} className={cn("relative", className)}>
        {children}
      </div>
    </SelectContext.Provider>
  );
}

export interface SelectTriggerProps {
  /** Classes merged onto the trigger button. */
  className?: string;
  /** Accessible name when no visible label is linked. */
  "aria-label"?: string;
  /** Element id labelling the trigger button. */
  "aria-labelledby"?: string;
  children: ReactNode;
}

export function SelectTrigger({
  className,
  "aria-label": ariaLabel,
  "aria-labelledby": ariaLabelledBy,
  children,
}: SelectTriggerProps) {
  const ctx = useSelectContext("SelectTrigger");
  const rotate = useTransform(ctx.progress, (p) =>
    ctx.reduce ? (ctx.open ? 180 : 0) : Math.min(1, Math.max(0, p)) * 180,
  );
  return (
    <motion.button
      type="button"
      id={ctx.triggerId}
      disabled={ctx.disabled}
      aria-haspopup="listbox"
      aria-expanded={ctx.open}
      aria-controls={ctx.listId}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      // `detail` is 0 for a click the keyboard made (Enter, Space): no unfold.
      onClick={(event) => ctx.setOpen(!ctx.open, false, event.detail === 0)}
      onKeyDown={(event) => {
        if (
          !ctx.open &&
          (event.key === "ArrowDown" || event.key === "ArrowUp")
        ) {
          event.preventDefault();
          ctx.setOpen(true, false, true);
        }
      }}
      className={cn(
        "relative z-10 flex h-8 w-full min-w-0 items-center justify-between gap-2 rounded-md border border-border-strong bg-background px-3 text-ui text-foreground transition-colors duration-150",
        "hover:border-muted-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring",
        "disabled:pointer-events-none disabled:opacity-50",
        className,
      )}
    >
      {children}
      <motion.span
        aria-hidden
        style={{ rotate }}
        className="text-muted-foreground"
      >
        <ChevronDown className="h-4 w-4" />
      </motion.span>
    </motion.button>
  );
}

export interface SelectValueProps {
  /** Text shown while nothing is selected. Default: "Select" */
  placeholder?: string;
  /** Classes merged onto the label wrapper. */
  className?: string;
}

export function SelectValue({ placeholder, className }: SelectValueProps) {
  const ctx = useSelectContext("SelectValue");
  const label = ctx.labelFor(ctx.value);
  const text = label ?? placeholder ?? "Select";
  // A pick from the keyboard swaps the label at once; reduced motion keeps a
  // short crossfade without the travel.
  const still = ctx.instant || ctx.reduce;
  const swap = ctx.instant ? INSTANT : ctx.reduce ? { duration: 0.12 } : LABEL_IN;
  return (
    // Both labels share one grid cell, so the outgoing one never takes space
    // or moves the chevron, and both truncate the same way.
    <span className={cn("grid min-w-0 flex-1 overflow-hidden text-start", className)}>
      <AnimatePresence initial={false}>
        <motion.span
          key={text}
          title={typeof text === "string" ? text : undefined}
          initial={still ? { opacity: 0 } : { opacity: 0, y: "70%" }}
          animate={{ opacity: 1, y: "0%" }}
          exit={
            still
              ? { opacity: 0, transition: swap }
              : { opacity: 0, y: "-70%", transition: LABEL_OUT }
          }
          transition={swap}
          className={cn(
            "col-start-1 row-start-1 block truncate",
            label ? "text-foreground" : "text-muted-foreground",
          )}
        >
          {text}
        </motion.span>
      </AnimatePresence>
    </span>
  );
}

export interface SelectContentProps {
  /** Classes merged onto the options panel. */
  className?: string;
  children: ReactNode;
}

export function SelectContent({ className, children }: SelectContentProps) {
  const ctx = useSelectContext("SelectContent");
  const panelRef = useRef<HTMLDivElement>(null);
  const [availableHeight, setAvailableHeight] = useState<number>();
  const { open, progress, reduce, setPlacement } = ctx;
  const { activeId, onKeyDown, moveTo } = useListbox({
    open,
    rows: ctx.rows,
    selected: ctx.value,
    list: panelRef,
  });
  const [glide, setGlide] = useState(true);
  const active = useMemo<ActiveOption>(
    () => ({ activeId, glide, setActive: moveTo }),
    [activeId, glide, moveTo],
  );

  // Keep descendants laid out while hidden: display:none resets nested
  // scrollers in Chromium. Collapse only the hidden outer footprint after
  // exit so it cannot extend page scrolling. Opening restores the full box
  // before measurement or focus; neither layout change is animated.
  const [exiting, setExiting] = useState(false);
  const [wasOpen, setWasOpen] = useState(open);
  if (open !== wasOpen) {
    setWasOpen(open);
    if (!open) setExiting(true);
  }
  const present = open || exiting;
  useMotionValueEvent(progress, "animationComplete", () => {
    if (progress.get() === 0) setExiting(false);
  });

  // Bound long menus by the visible part of the nearest scroll panes.
  useLayoutEffect(() => {
    if (!open) return;
    const trigger = document.getElementById(ctx.triggerId);
    const panel = panelRef.current;
    if (!trigger || !panel) return;
    const bounds: HTMLElement[] = [];
    for (let el = trigger.parentElement; el && el !== document.body; el = el.parentElement) {
      if (getComputedStyle(el).overflowY !== "visible") bounds.push(el);
    }
    const measure = () => {
      const rect = trigger.getBoundingClientRect();
      const clips = bounds.map((el) => el.getBoundingClientRect());
      const above = rect.top - Math.max(0, ...clips.map((r) => r.top));
      const below = Math.min(window.innerHeight, ...clips.map((r) => r.bottom)) - rect.bottom;
      const flip = below < panel.scrollHeight + GAP * 2 && above > below;
      setPlacement(flip ? "top" : "bottom");
      setAvailableHeight(Math.max(0, (flip ? above : below) - GAP * 2));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(trigger);
    if (panel.firstElementChild) observer.observe(panel.firstElementChild);
    for (const el of bounds) {
      observer.observe(el);
      el.addEventListener("scroll", measure);
    }
    return () => {
      observer.disconnect();
      for (const el of bounds) el.removeEventListener("scroll", measure);
    };
  }, [open, ctx.triggerId, setPlacement]);

  const isTop = ctx.placement === "top";
  const y = useTransform(progress, [0, 1], [reduce ? 0 : isTop ? GAP : -GAP, 0]);
  const opacity = useTransform(progress, [0, 1], [0, 1]);

  return (
    <motion.div
      ref={panelRef}
      id={ctx.listId}
      role="listbox"
      aria-labelledby={ctx.triggerId}
      aria-hidden={!open}
      inert={!open}
      onKeyDown={(event) => {
        // Set before the key moves the active option, so its highlight jumps.
        setGlide(false);
        // Tab leaves the list from the trigger, so focus moves on to the
        // control after the select rather than into the closing panel.
        if (event.key === "Tab") ctx.close(false, true);
        else onKeyDown(event);
      }}
      onPointerMove={(event) => {
        if (event.pointerType !== "touch") setGlide(true);
      }}
      style={{
        visibility: present ? undefined : "hidden",
        maxHeight: present ? availableHeight : 0,
        borderWidth: present ? undefined : 0,
        y,
        opacity,
        pointerEvents: open ? "auto" : "none",
        marginTop: isTop ? 0 : GAP,
        marginBottom: isTop ? GAP : 0,
      }}
      className={cn(
        "absolute inset-x-0 z-20 overflow-y-auto overscroll-contain rounded-lg border border-border bg-popover text-popover-foreground shadow-popover",
        isTop ? "bottom-full" : "top-full",
        className,
      )}
    >
      <ActiveOptionContext.Provider value={active}>
        <motion.div
          initial={false}
          animate={open ? "show" : "hidden"}
          className="p-1"
        >
          {children}
        </motion.div>
      </ActiveOptionContext.Provider>
    </motion.div>
  );
}

export interface SelectItemProps {
  /** Value reported when this option is picked. */
  value: string;
  /** Prevents picking this option. Default: false */
  disabled?: boolean;
  /** Classes merged onto the option button. */
  className?: string;
  children: ReactNode;
}

export function SelectItem({
  value,
  disabled = false,
  className,
  children,
}: SelectItemProps) {
  const ctx = useSelectContext("SelectItem");
  const { activeId, glide, setActive } = useContext(ActiveOptionContext);
  const selected = ctx.value === value;
  const active = activeId === value;
  const label = typeof children === "string" ? children : value;

  useLayoutEffect(() => {
    ctx.register(value, label, disabled);
  }, [ctx.register, value, label, disabled]);
  useLayoutEffect(() => () => ctx.unregister(value), [ctx.unregister, value]);

  return (
    <motion.div custom={ctx.instant} variants={ctx.reduce ? undefined : ITEM_VARIANTS}>
      <button
        type="button"
        role="option"
        aria-selected={selected}
        disabled={disabled}
        // One tab stop: the active option, which focus follows while open.
        tabIndex={active ? 0 : -1}
        data-listbox-id={value}
        // A resting pointer makes this the active option, so the highlight
        // follows the mouse the same way it follows the arrow keys.
        onPointerMove={(event) => {
          if (event.pointerType !== "touch" && !disabled && !active) setActive(value);
        }}
        // Enter or Space on the option (`detail` 0) closes without folding.
        onClick={(event) => ctx.select(value, event.detail === 0)}
        className={cn(
          MENU_ITEM_CLASS,
          "min-h-8 justify-between gap-2 rounded-md px-2 text-start text-ui text-foreground focus-visible:-outline-offset-2 [overflow-wrap:anywhere]",
          "disabled:pointer-events-none disabled:opacity-50",
          className,
        )}
      >
        {/* One highlight for the whole list: it glides after the pointer and
            jumps after a key. The selected option is marked by its check. */}
        {active && !disabled ? (
          <MenuItemHighlight
            layoutId={`${ctx.listId}-highlight`}
            reduce={ctx.reduce}
            instant={!glide}
          />
        ) : null}
        <span className="flex min-w-0 flex-1 items-center gap-2">{children}</span>
        {selected ? <Check aria-hidden="true" className="h-3.5 w-3.5 shrink-0" /> : null}
      </button>
    </motion.div>
  );
}
