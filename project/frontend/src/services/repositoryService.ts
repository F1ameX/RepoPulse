import api, { ApiError } from './api';
import type {
  ValidatedRepository,
  CreateAnalysisRequest,
  CreateAnalysisResponse,
  AnalysisStatus,
  HistoryPage,
  Report,
  ReportSummary,
} from '@/types';

export type {
  ValidatedRepository,
  CreateAnalysisRequest,
  CreateAnalysisResponse,
  AnalysisStatus,
  AnalysisStatusValue,
} from '@/types';

function parseValidatedRepository(data: unknown): ValidatedRepository {
  const value = data as Partial<ValidatedRepository> | null;
  const repository = value?.repository;
  if (
    !repository ||
    repository.platform !== 'github' ||
    typeof repository.github_id !== 'string' ||
    !repository.github_id ||
    typeof repository.owner !== 'string' ||
    !/^[A-Za-z0-9-]+$/.test(repository.owner) ||
    typeof repository.name !== 'string' ||
    !/^[A-Za-z0-9_.-]+$/.test(repository.name) ||
    repository.canonical_url !==
      `https://github.com/${repository.owner}/${repository.name}`.toLowerCase() ||
    !(repository.default_branch === null || typeof repository.default_branch === 'string') ||
    !(
      repository.commit_sha === null ||
      (typeof repository.commit_sha === 'string' && /^[0-9a-f]{40}$/.test(repository.commit_sha))
    ) ||
    !(
      value?.moved_from === null ||
      (typeof value?.moved_from === 'string' &&
        /^https:\/\/github\.com\/[a-z0-9-]+\/[a-z0-9_.-]+$/.test(value.moved_from))
    )
  ) {
    throw new ApiError('REPOSITORY_CHECK_FAILED', 'Не удалось проверить доступность репозитория');
  }
  return value as ValidatedRepository;
}

function parseHistoryPage(data: unknown): HistoryPage {
  const page = data as Partial<HistoryPage> | null;
  const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
  if (
    !page ||
    !Array.isArray(page.items) ||
    page.items.length > 20 ||
    !(
      page.next_cursor === null ||
      (typeof page.next_cursor === 'string' && page.next_cursor.length > 0)
    )
  ) {
    throw new ApiError('INVALID_HISTORY', 'Не удалось загрузить историю');
  }
  const items = page.items.map((item: ReportSummary) => {
    if (
      !item ||
      typeof item.report_id !== 'string' ||
      !uuid.test(item.report_id) ||
      typeof item.completed_at !== 'string' ||
      !Number.isFinite(Date.parse(item.completed_at)) ||
      typeof item.partial !== 'boolean' ||
      !(
        item.overall_score === null ||
        (typeof item.overall_score === 'number' &&
          Number.isFinite(item.overall_score) &&
          item.overall_score >= 0 &&
          item.overall_score <= 100)
      )
    ) {
      throw new ApiError('INVALID_HISTORY', 'Не удалось загрузить историю');
    }
    try {
      parseValidatedRepository({ repository: item.repository, moved_from: null });
    } catch {
      throw new ApiError('INVALID_HISTORY', 'Не удалось загрузить историю');
    }
    return item;
  });
  if (new Set(items.map((item) => item.report_id)).size !== items.length) {
    throw new ApiError('INVALID_HISTORY', 'Не удалось загрузить историю');
  }
  return { items, next_cursor: page.next_cursor };
}

export const repositoryService = {
  async validateRepository(
    repositoryUrl: string,
    signal?: AbortSignal,
  ): Promise<ValidatedRepository> {
    const { data } = await api.post<unknown>(
      '/repositories/validate',
      { repository_url: repositoryUrl },
      { signal },
    );
    return parseValidatedRepository(data);
  },

  async createAnalysis(
    payload: CreateAnalysisRequest,
    signal?: AbortSignal,
  ): Promise<CreateAnalysisResponse> {
    const { data } = await api.post('/analyses', payload, {
      timeout: 35_000,
      signal,
    });
    return data;
  },

  async getAnalysis(analysisId: string, signal?: AbortSignal): Promise<AnalysisStatus> {
    const { data } = await api.get(`/analyses/${encodeURIComponent(analysisId)}`, {
      timeout: 15_000,
      signal,
    });
    return data;
  },

  async getReport(reportId: string, signal?: AbortSignal): Promise<Report> {
    const { data } = await api.get(`/reports/${encodeURIComponent(reportId)}`, {
      timeout: 15_000,
      signal,
    });
    return data;
  },

  async listReports(cursor?: string, signal?: AbortSignal): Promise<HistoryPage> {
    const { data } = await api.get<HistoryPage>('/reports', {
      params: { cursor },
      timeout: 15_000,
      signal,
    });
    return parseHistoryPage(data);
  },
};
