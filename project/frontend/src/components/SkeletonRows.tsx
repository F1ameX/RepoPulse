export function SkeletonRows({ compact = false }: { compact?: boolean }) {
  return (
    <div
      className={compact ? 'skeletonRows skeletonRowsCompact' : 'skeletonRows'}
      aria-hidden="true"
    >
      <span />
      <span />
      <span />
    </div>
  );
}
