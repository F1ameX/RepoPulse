import type { ReportSummary } from '@/types';

export type HistoryView = {
  items: ReportSummary[];
  nextCursor: string | null;
  scrollY: number;
};

let saved: { context: string; view: HistoryView } | null = null;

export function readHistoryView(context: string): HistoryView | null {
  return saved?.context === context ? saved.view : null;
}

export function saveHistoryView(context: string, view: HistoryView) {
  saved = { context, view };
}

export function clearHistoryView() {
  saved = null;
}
