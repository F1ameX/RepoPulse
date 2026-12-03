import type { CSSProperties } from 'react';
import { cn } from '@/lib/utils';
import styles from './Analysis.module.css';

export function ScoreMeter({
  value,
  label,
  className,
}: {
  value: number;
  label: string;
  className: string;
}) {
  return (
    <span className={cn(styles.meter, className)}>
      <meter className={styles.meterValue} min={0} max={100} value={value} aria-label={label} />
      <span aria-hidden="true" style={{ '--score-fill': value / 100 } as CSSProperties} />
    </span>
  );
}
