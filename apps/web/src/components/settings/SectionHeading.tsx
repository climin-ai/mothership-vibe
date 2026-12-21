/**
 * Shared Settings section heading (title + one-line description). Lives here
 * so both SettingsDialog's inline sections and standalone section components
 * (UsageSection) render the identical header.
 */
export function SectionHeading({ title, description }: { title: string; description: string }) {
  return (
    <div className="flex flex-col gap-1">
      <h2 className="text-title font-semibold text-foreground">{title}</h2>
      <p className="text-ui text-muted-foreground">{description}</p>
    </div>
  );
}
