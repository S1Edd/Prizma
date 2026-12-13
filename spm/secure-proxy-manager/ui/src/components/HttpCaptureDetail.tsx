import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { getData, getErrorMessage } from '../lib/api';

type Phase = 'request' | 'response' | 'final';
interface Body { state: string; file?: string; bytes: number; complete: boolean; truncated?: boolean }
interface Part { method?: string; url?: string; status?: number; protocol?: string; origin: string; linked: boolean; headers: Record<string, string[]>; body: Body }
interface Row { id: string; timestamp: string; client_ip: string; method: string; url: string; status: number; has_request: boolean; has_response: boolean; has_final: boolean }
interface Detail extends Row { request?: Part; response?: Part; final?: Part }
interface Preview { text: string; format: string; bytes: number; stored_bytes: number; complete: boolean; preview_truncated: boolean; decode_error: string }
const inputClass = 'rounded-control border border-line bg-surface px-3 py-2 text-sm text-ink';
const titles: Record<Phase, string> = { request: 'Запрос', response: 'Ответ сервера', final: 'Ответ WAF' };
function size(n: number) { return n < 1024 ? n + ' Б' : n < 1048576 ? (n / 1024).toFixed(1) + ' КиБ' : (n / 1048576).toFixed(1) + ' МиБ'; }
function pretty(text: string) {
  try { return JSON.stringify(JSON.parse(text), null, 2); } catch { return text; }
}
function BodyView({ id, phase, part }: { id: string; phase: Phase; part: Part }) {
  const [view, setView] = useState<'original' | 'json'>('original');
  const preview = useQuery({
    queryKey: ['http-capture-body', id, phase, part.body.bytes],
    queryFn: () => getData<Preview>(`http-captures/${id}/body/${phase}?preview=1`),
    enabled: Boolean(part.body.file),
    staleTime: Infinity,
  });
  return <section className="space-y-3">
    <div className="flex flex-wrap items-center gap-3">
      <h3 className="font-semibold">Тело</h3>
      <span className="text-sm text-ink-muted">{size(part.body.bytes)} сохранено</span>
      {part.body.file && <a className="text-sm text-accent underline" href={`/api/http-captures/${id}/body/${phase}`}>Скачать исходные байты</a>}
      {preview.data?.format === 'text' && <select aria-label="Формат просмотра тела" className={inputClass} value={view} onChange={e => setView(e.target.value as 'original' | 'json')}>
        <option value="original">Текст</option><option value="json">Форматировать JSON</option>
      </select>}
    </div>
    {!part.body.complete && <p role="status" className="text-sm text-warning">Тело сохранено не полностью: достигнут лимит или чтение прервано. Скачивание содержит только сохранённые байты.</p>}
    {part.body.state === 'storage_error' && <p role="alert" className="text-danger">Ошибка хранилища захвата.</p>}
    {part.body.state === 'read_error' && <p role="alert" className="text-danger">Ошибка чтения тела.</p>}
    {part.body.state === 'empty' && <p className="text-sm text-ink-muted">Пустое тело.</p>}
    {part.body.file && preview.isPending && <p role="status">Загрузка тела…</p>}
    {preview.isError && <p role="alert" className="text-danger">{getErrorMessage(preview.error, 'Тело недоступно.')}</p>}
    {preview.data && <>
      {preview.data.preview_truncated && <p className="text-sm text-warning">Предпросмотр ограничен 256 КиБ. Скачайте файл для просмотра всех сохранённых данных.</p>}
      {preview.data.decode_error && <p className="text-sm text-warning">Не удалось полностью декодировать сжатое тело: {preview.data.decode_error}</p>}
      <p className="text-xs text-ink-muted">{preview.data.format === 'hex' ? 'Бинарные данные: HEX' : 'Текст; gzip и deflate декодируются для просмотра'}</p>
      <pre tabIndex={0} aria-label="Содержимое тела" className="max-h-[32rem] overflow-auto whitespace-pre-wrap break-all rounded-control border border-line bg-surface-muted p-4 font-mono text-xs text-ink">{view === 'json' && preview.data.format === 'text' ? pretty(preview.data.text) : preview.data.text}</pre>
    </>}
  </section>;
}
export function HttpCaptureDetail({ id }: { id: string }) {
  const [phase, setPhase] = useState<Phase>('request');
  const detail = useQuery({
    queryKey: ['http-capture', id],
    queryFn: () => getData<Detail>(`http-captures/${id}`),
    refetchInterval: 3000,
  });
  if (detail.isError) return <p role="alert" className="text-danger">{getErrorMessage(detail.error, 'Запись недоступна.')}</p>;
  if (!detail.data) return <p role="status">Загрузка записи…</p>;
  const d = detail.data;
  const part = d[phase];
  return <div className="flex min-w-0 flex-col gap-4 border-t border-line-subtle pt-4">
    <h3 className="text-sm font-semibold text-ink">HTTP request / response</h3>
    <div role="tablist" aria-label="Части HTTP-обмена" className="flex flex-wrap gap-2">
      {(['request', 'response', 'final'] as Phase[]).map(p => <button type="button" role="tab" key={p} id={`capture-tab-${p}`} aria-controls="capture-part" aria-selected={p === phase} className={inputClass + (p === phase ? ' font-semibold ring-2 ring-accent' : '')} onClick={() => setPhase(p)}>{titles[p]}{d[p] ? ' ✓' : ''}</button>)}
    </div>
    <div id="capture-part" role="tabpanel" aria-labelledby={`capture-tab-${phase}`} className="space-y-4">
      {!part ? <p className="text-sm text-ink-muted">{phase === 'request' ? 'Запрос не захвачен или ещё не доставлен.' : phase === 'response' ? d.final ? 'Ответ исходного сервера отсутствует: запрос мог быть заблокирован WAF.' : 'Ответ ещё не получен. Для CONNECT видны только данные HTTP-туннеля; его содержимое требует расшифровки.' : 'WAF не сформировал отдельного ответа.'}</p> : <>
        <p className="text-sm">{part.protocol} {part.status || part.method} · {part.origin === 'waf' ? 'Сформирован WAF' : part.origin === 'upstream' ? 'Исходный сервер' : 'Клиент'}</p>
        {phase !== 'final' && !part.linked && <p className="text-sm text-warning">Общий идентификатор транзакции отсутствует. Запись показана отдельно, без предположительной связи.</p>}
        <section className="space-y-2">
          <h3 className="font-semibold">Заголовки</h3>
          <div className="overflow-x-auto"><table className="w-full text-left text-sm"><thead><tr><th scope="col" className="p-2">Имя</th><th scope="col" className="p-2">Значение</th></tr></thead>
            <tbody>{Object.entries(part.headers || {}).flatMap(([name, values]) => values.map((value, i) => <tr key={name + i} className="border-t border-line-subtle"><th scope="row" className="p-2 align-top font-mono font-normal">{name}</th><td className="break-all p-2 font-mono">{value}</td></tr>))}</tbody>
          </table></div>
        </section>
        <BodyView key={id + phase} id={id} phase={phase} part={part} />
      </>}
    </div>
  </div>;
}
