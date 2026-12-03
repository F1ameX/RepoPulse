import type { ReactNode } from 'react';
import { cn } from '@/lib/utils';
import styles from './Analysis.module.css';

export function MetadataList({
  fields,
  className,
}: {
  fields: ReadonlyArray<readonly [string, ReactNode]>;
  className?: string;
}) {
  const visible = fields.filter(([, value]) => value != null && value !== '');
  if (!visible.length) return null;

  return (
    <dl className={cn(styles.metadataList, className)}>
      {visible.map(([label, value]) => (
        <div key={label}>
          <dt className={styles.metadataLabel}>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}
