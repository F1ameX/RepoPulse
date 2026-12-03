import { afterEach, expect, it, vi } from 'vitest';
import api from './api';
import { repositoryService } from './repositoryService';

const valid = {
  repository: {
    platform: 'github',
    github_id: '1',
    owner: 'Owner',
    name: 'Repo',
    canonical_url: 'https://github.com/owner/repo',
    default_branch: null,
    commit_sha: null,
  },
  moved_from: null,
};
afterEach(() => vi.restoreAllMocks());

it.each([
  null,
  {},
  '<html>Proxy error</html>',
  { moved_from: null },
  { ...valid, moved_from: 'https://example.com/a/b' },
  { ...valid, repository: { ...valid.repository, github_id: null } },
  { ...valid, repository: { ...valid.repository, canonical_url: 'https://example.com/a/b' } },
  { ...valid, repository: { ...valid.repository, commit_sha: '' } },
])('does not declare success for a malformed API response: %j', async (data) => {
  vi.spyOn(api, 'post').mockResolvedValue({ data });
  await expect(
    repositoryService.validateRepository('https://github.com/owner/repo'),
  ).rejects.toMatchObject({
    code: 'REPOSITORY_CHECK_FAILED',
  });
});

it('accepts unknown branch/revision and preserves the original input and abort signal', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ data: valid });
  const signal = new AbortController().signal;
  const url = ' HTTPS://GitHub.com/Owner/Repo.git/ ';
  await expect(repositoryService.validateRepository(url, signal)).resolves.toEqual(valid);
  expect(post).toHaveBeenCalledWith('/repositories/validate', { repository_url: url }, { signal });
});

it('does not strip .git twice from confirmed metadata', async () => {
  const data = {
    ...valid,
    repository: {
      ...valid.repository,
      name: 'repo.git',
      canonical_url: 'https://github.com/owner/repo.git',
    },
    moved_from: 'https://github.com/old/repo.git',
  };
  vi.spyOn(api, 'post').mockResolvedValue({ data });
  await expect(
    repositoryService.validateRepository('https://github.com/old/repo.git.git'),
  ).resolves.toEqual(data);
});

const historyItem = {
  report_id: '00000000-0000-4000-8000-000000000001',
  repository: valid.repository,
  completed_at: '2026-12-01T10:00:00Z',
  overall_score: 0,
  partial: false,
};

it('reads history using the opaque cursor and preserves null, zero and partial', async () => {
  const data = {
    items: [
      historyItem,
      {
        ...historyItem,
        report_id: '00000000-0000-4000-8000-000000000002',
        overall_score: null,
        partial: true,
      },
    ],
    next_cursor: 'opaque-token',
  };
  const get = vi.spyOn(api, 'get').mockResolvedValue({ data });
  const signal = new AbortController().signal;
  await expect(repositoryService.listReports('previous-token', signal)).resolves.toEqual(data);
  expect(get).toHaveBeenCalledWith('/reports', {
    params: { cursor: 'previous-token' },
    timeout: 15_000,
    signal,
  });
});

it.each([
  null,
  {},
  { items: [], next_cursor: 0 },
  { items: [historyItem] },
  { items: [{ ...historyItem, overall_score: undefined }], next_cursor: null },
  { items: [{ ...historyItem, overall_score: 101 }], next_cursor: null },
  { items: [{ ...historyItem, partial: undefined }], next_cursor: null },
  { items: [{ ...historyItem, completed_at: 'invalid' }], next_cursor: null },
  { items: [{ ...historyItem, repository: null }], next_cursor: null },
  { items: [historyItem, historyItem], next_cursor: null },
  { items: Array.from({ length: 21 }, () => historyItem), next_cursor: null },
])('rejects malformed history instead of displaying an empty success: %j', async (data) => {
  vi.spyOn(api, 'get').mockResolvedValue({ data });
  await expect(repositoryService.listReports()).rejects.toMatchObject({ code: 'INVALID_HISTORY' });
});
