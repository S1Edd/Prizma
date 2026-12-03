import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { HttpCaptureDetail } from './HttpCaptureDetail';

const { read } = vi.hoisted(() => ({ read: vi.fn() }));
vi.mock('../lib/api', () => ({
  getData: read,
  getErrorMessage: (_error: unknown, fallback: string) => fallback,
}));
afterEach(() => { cleanup(); read.mockReset(); });

describe('HTTP traffic inspection', () => {
  it('opens an exchange, preserves repeated headers and renders captured HTML as text', async () => {
    const id = 'a'.repeat(32);
    const url = 'http://example.test/echo?q=hello';
    const unsafeText = '<script>window.captureShouldNeverExecute = true</script>';
    const row = { id, url, method: 'POST', client_ip: '192.0.2.10', timestamp: '2026-11-27T18:00:00Z', status: 200, has_request: true, has_response: true, has_final: false };
    read.mockImplementation(async (path: string) => {
      if (path === 'http-captures') return { items: [row], retention_days: 7, quota_bytes: 1073741824 };
      if (path.endsWith('/body/request?preview=1')) return { text: unsafeText, format: 'text', stored_bytes: 70, complete: true };
      if (path.endsWith('/body/response?preview=1')) return { text: 'server reply', format: 'text', stored_bytes: 12, complete: false };
      return {
        ...row,
        request: { protocol: 'HTTP/1.1', method: 'POST', linked: true, origin: 'client', headers: { 'X-Repeat': ['first', 'second'] }, body: { state: 'stored', file: id + '-request.body', bytes: 70, complete: true } },
        response: { protocol: 'HTTP/1.1', status: 200, linked: true, origin: 'upstream', headers: {}, body: { state: 'stored', file: id + '-response.body', bytes: 12, complete: false } },
      };
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const user = userEvent.setup();
    const { container } = render(<QueryClientProvider client={client}><HttpCaptureDetail id={'a'.repeat(32)} /></QueryClientProvider>);
    expect(await screen.findByText('first')).toBeInTheDocument();
    expect(screen.getByText('second')).toBeInTheDocument();
    expect(await screen.findByLabelText('Содержимое тела')).toHaveTextContent(unsafeText);
    expect(container.querySelector('script')).toBeNull();
    expect(screen.getByRole('link', { name: 'Скачать исходные байты' })).toHaveAttribute('href', '/api/http-captures/' + id + '/body/request');
    await user.click(screen.getByRole('tab', { name: /Ответ сервера/ }));
    expect(await screen.findByText('server reply')).toBeInTheDocument();
    expect(screen.getByText(/Тело сохранено не полностью/)).toBeInTheDocument();
    cleanup();
    client.clear();
  });

  it('shows a backend error instead of claiming the traffic list is empty', async () => {
    read.mockRejectedValue(new Error('backend offline'));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><HttpCaptureDetail id={'a'.repeat(32)} /></QueryClientProvider>);
    expect(await screen.findByRole('alert')).toHaveTextContent('Запись недоступна.');
    expect(screen.queryByText(/Записей нет/)).not.toBeInTheDocument();
    cleanup();
    client.clear();
  });
});
