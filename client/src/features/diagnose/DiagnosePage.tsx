import { useMutation } from '@tanstack/react-query';
import {
  CheckCircle2,
  CircleHelp,
  Download,
  Search,
  XCircle,
} from 'lucide-react';
import { useEffect, useId } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { PageIntro } from '@/components/PageStates';
import { AutocompleteInput } from '@/components/ui/autocomplete-input';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { EvidenceList, Fixes } from '@/features/health/FindingCard';
import { useStreams } from '@/features/streams/useStreams';
import { useSubjectSuggestions } from '@/features/subjects/useSubjectSuggestions';
import {
  type DeliveryCheck,
  type DeliveryReport,
  type DeliveryRequest,
  type DeliveryTarget,
  natsApi,
} from '@/lib/api';
import { showErrorToast } from '@/lib/error-utils';
import { cn } from '@/lib/utils';

const TARGETS: { value: DeliveryTarget; label: string }[] = [
  { value: 'subscriber', label: 'Core subscriber' },
  { value: 'stream', label: 'Stream' },
  { value: 'consumer', label: 'Consumer' },
  { value: 'kv', label: 'KV key' },
];

const FIELDS = ['subject', 'stream', 'consumer', 'bucket', 'key'] as const;

const STATUS = {
  ok: { icon: CheckCircle2, label: 'passed', tone: 'text-success' },
  fail: { icon: XCircle, label: 'failed', tone: 'text-destructive' },
  unknown: {
    icon: CircleHelp,
    label: 'unknown',
    tone: 'text-muted-foreground',
  },
} as const;

/** The checks as Markdown, for an incident ticket. */
export function deliveryMarkdown(r: DeliveryReport): string {
  const mark = { ok: '✓', fail: '✗', unknown: '?' };
  const lines = [
    `# Why didn't a message on \`${r.subject}\` arrive? (${r.target})`,
    '',
  ];
  const cause = r.checks.find((c) => c.id === r.cause);
  lines.push(
    cause ? `Most likely cause: ${cause.detail}` : 'No check failed.',
    ''
  );
  if (r.trace) lines.push(`Trace: ${r.trace.summary}`, '');
  for (const c of r.checks) {
    lines.push(`- ${mark[c.status]} ${c.title}: ${c.detail}`);
    for (const e of c.evidence ?? [])
      lines.push(`  - ${e.label}: ${e.value} (${e.source})`);
    for (const x of c.fixes ?? [])
      if (x.cli) lines.push(`  - Fix: ${x.label}: \`${x.cli}\``);
  }
  return lines.join('\n');
}

function download(r: DeliveryReport) {
  const url = URL.createObjectURL(
    new Blob([deliveryMarkdown(r)], { type: 'text/markdown' })
  );
  const a = document.createElement('a');
  a.href = url;
  a.download = `nats-delivery-${r.subject}.md`;
  a.click();
  URL.revokeObjectURL(url);
}

function CheckItem({ c, cause }: { c: DeliveryCheck; cause: boolean }) {
  const s = STATUS[c.status];
  return (
    <li
      className={cn(
        'rounded-lg border bg-card p-4',
        cause && 'border-destructive/50'
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <s.icon className={cn('size-5', s.tone)} aria-label={s.label} />
        <h3 className="font-semibold">{c.title}</h3>
        {cause && (
          <span className="rounded-full bg-destructive/10 px-2 py-0.5 text-xs font-medium text-destructive">
            Most likely cause
          </span>
        )}
      </div>
      <p className="mt-1 text-sm">{c.detail}</p>
      <EvidenceList evidence={c.evidence ?? []} />
      <Fixes fixes={c.fixes} />
    </li>
  );
}

export function DiagnosePage() {
  const [params, setParams] = useSearchParams();
  const suggestions = useSubjectSuggestions();
  const { data: streams } = useStreams();
  const id = useId();
  const target = (params.get('target') as DeliveryTarget) || 'subscriber';
  const get = (f: (typeof FIELDS)[number]) => params.get(f) ?? '';
  const set = (f: string, v: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (v) next.set(f, v);
        else next.delete(f);
        return next;
      },
      { replace: true }
    );

  const run = useMutation({
    mutationFn: (req: DeliveryRequest) => natsApi.diagnoseDelivery(req),
    onError: (e) => showErrorToast('run the delivery checks', e),
  });
  const submit = () => {
    const req: DeliveryRequest = { target };
    for (const f of FIELDS) if (get(f).trim()) req[f] = get(f).trim();
    run.mutate(req);
  };
  // A shared link with ?run=1 runs straight away; the checks only read, and the trace is trace-only.
  // biome-ignore lint/correctness/useExhaustiveDependencies: once on load
  useEffect(() => {
    if (params.get('run')) submit();
  }, []);

  const ready =
    target === 'kv'
      ? get('bucket') && get('key')
      : get('subject') &&
        (target !== 'consumer' || (get('stream') && get('consumer')));
  const r = run.data;
  const field = (
    f: (typeof FIELDS)[number],
    label: string,
    placeholder: string
  ) => (
    <div>
      <label htmlFor={`${id}-${f}`} className="mb-1 block text-sm font-medium">
        {label}
      </label>
      {f === 'subject' || f === 'stream' ? (
        <AutocompleteInput
          id={`${id}-${f}`}
          value={get(f)}
          onChange={(v) => set(f, v)}
          suggestions={
            f === 'subject'
              ? suggestions
              : (streams?.streams ?? []).flatMap((s) => s.config?.name ?? [])
          }
          placeholder={placeholder}
        />
      ) : (
        <Input
          id={`${id}-${f}`}
          value={get(f)}
          onChange={(e) => set(f, e.target.value)}
          placeholder={placeholder}
        />
      )}
    </div>
  );

  return (
    <div className="space-y-4 p-4 sm:p-6">
      <PageIntro description="Checks each step a message takes, in order, and stops at the most likely reason it didn't arrive. Nothing is published for real: the test trace is trace-only." />
      <form
        className="space-y-3 rounded-lg border bg-card p-4"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <fieldset>
          <legend className="mb-1 text-sm font-medium">
            Where should it arrive?
          </legend>
          <div className="flex flex-wrap gap-2">
            {TARGETS.map((t) => (
              <label
                key={t.value}
                className={cn(
                  'cursor-pointer rounded-md border px-3 py-1.5 text-sm',
                  target === t.value
                    ? 'border-primary bg-primary/5 text-primary'
                    : 'hover:bg-muted'
                )}
              >
                <input
                  type="radio"
                  name={`${id}-target`}
                  value={t.value}
                  checked={target === t.value}
                  onChange={() => set('target', t.value)}
                  className="sr-only"
                />
                {t.label}
              </label>
            ))}
          </div>
        </fieldset>
        <div className="grid gap-3 sm:grid-cols-2">
          {target === 'kv' ? (
            <>
              {field('bucket', 'Bucket', 'e.g., config')}
              {field('key', 'Key', 'e.g., feature.flags')}
            </>
          ) : (
            <>
              {field('subject', 'Subject', 'e.g., orders.eu.created')}
              {target === 'stream' &&
                field('stream', 'Stream (optional)', 'any stream that matches')}
              {target === 'consumer' && (
                <>
                  {field('stream', 'Stream', 'e.g., ORDERS')}
                  {field('consumer', 'Consumer', 'e.g., processor')}
                </>
              )}
            </>
          )}
        </div>
        <Button type="submit" disabled={!ready || run.isPending}>
          <Search className="size-4" aria-hidden="true" />
          {run.isPending ? 'Checking…' : 'Check'}
        </Button>
      </form>

      {r && (
        <section aria-label="Checks" className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <p className="text-sm font-medium">
              {r.cause
                ? `Stopped at: ${r.checks.find((c) => c.id === r.cause)?.title}`
                : 'Every check passed.'}
            </p>
            <div className="ml-auto flex gap-2">
              <Link
                to={`/dashboard/trace?${new URLSearchParams({ subject: r.subject })}`}
                className="text-sm text-primary hover:underline"
              >
                Open in trace
              </Link>
              <Button size="sm" variant="outline" onClick={() => download(r)}>
                <Download className="size-3.5" aria-hidden="true" />
                Markdown
              </Button>
            </div>
          </div>
          {r.trace && (
            <p className="text-sm text-muted-foreground">
              Test trace: {r.trace.summary}
            </p>
          )}
          <ol className="space-y-3">
            {r.checks.map((c) => (
              <CheckItem key={c.id} c={c} cause={c.id === r.cause} />
            ))}
          </ol>
        </section>
      )}
    </div>
  );
}
