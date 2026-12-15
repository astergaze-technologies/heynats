import { useMutation } from '@tanstack/react-query';
import { Route } from 'lucide-react';
import { useId, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { ConfirmDialog } from '@/components/ConfirmDialog';
import { Gate } from '@/components/Gate';
import { EmptyState, PageIntro } from '@/components/PageStates';
import { AutocompleteInput } from '@/components/ui/autocomplete-input';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import {
  emptyHeaders,
  HeadersEditor,
  toHeaderObject,
} from '@/features/messaging/HeadersEditor';
import { useSubjectSuggestions } from '@/features/subjects/useSubjectSuggestions';
import { natsApi, type TraceResult, type TraceStep } from '@/lib/api';
import { showErrorToast } from '@/lib/error-utils';
import { cn } from '@/lib/utils';

// Connection kinds as numbered by nats-server.
const KIND = [
  'client',
  'route',
  'gateway',
  'system',
  'leaf node',
  'JetStream',
  'account',
];
const kind = (k: number) => KIND[k] ?? `kind ${k}`;

export function stepText(s: TraceStep, traceOnly: boolean): string {
  const who = s.name ? ` "${s.name}"` : '';
  switch (s.type) {
    case 'in':
      return `In from ${kind(s.kind)}${who}, account ${s.acc}, on ${s.subj}`;
    case 'sm':
      return `Subject mapped to ${s.to}`;
    case 'se':
      return `Exported to account ${s.acc} as ${s.to}`;
    case 'si':
      return `Service import ${s.from} → ${s.to} in account ${s.acc}`;
    case 'js':
      if (s.nointerest) return `Stream ${s.stream}: no interest, not stored`;
      return `${traceOnly ? 'Would be stored' : 'Stored'} in stream ${s.stream}`;
    case 'eg':
      if (s.hop) return `Out over ${kind(s.kind)}${who} to hop ${s.hop}`;
      return `Out to ${kind(s.kind)}${who} on ${s.sub}${s.queue ? ` (queue ${s.queue})` : ''}`;
  }
}

// Date.parse stops at milliseconds; servers report nanoseconds.
export const micros = (ts: string) =>
  Date.parse(ts) * 1000 +
  Number(ts.match(/\.\d{3}(\d{0,3})/)?.[1].padEnd(3, '0') ?? 0);

function Timeline({ r }: { r: TraceResult }) {
  const start = micros(r.hops[0]?.steps[0]?.ts ?? '');
  return (
    <ol className="space-y-3">
      {r.hops.map((h) => (
        <li key={h.hop ?? ''} className="rounded-lg border bg-card p-4">
          <h3 className="font-semibold">
            {h.server}
            <span className="ml-2 text-xs font-normal text-muted-foreground">
              {h.hop ? `hop ${h.hop}` : 'first server'}
            </span>
          </h3>
          <ul className="mt-2 space-y-1 text-sm">
            {h.steps.map((s, i) => (
              <li key={`${s.type}${i}`} className="flex gap-3">
                <span className="w-16 shrink-0 text-right font-mono text-xs text-muted-foreground">
                  +{((micros(s.ts) - start) / 1000).toFixed(2)}ms
                </span>
                <span className={cn(s.error && 'text-destructive')}>
                  {stepText(s, r.trace_only)}
                  {s.error && `: ${s.error}`}
                </span>
              </li>
            ))}
          </ul>
        </li>
      ))}
      {r.missing?.map((hop) => (
        <li
          key={hop}
          className="rounded-lg border border-dashed p-4 text-sm text-muted-foreground"
        >
          Hop {hop} didn't report: the server may be older than 2.11, or it
          didn't answer within 2s.
        </li>
      ))}
    </ol>
  );
}

export function TracePage() {
  const suggestions = useSubjectSuggestions();
  const [params] = useSearchParams();
  const [subject, setSubject] = useState(params.get('subject') ?? '');
  const [payload, setPayload] = useState('');
  const [headers, setHeaders] = useState(emptyHeaders);
  const [traceOnly, setTraceOnly] = useState(true);
  const [confirm, setConfirm] = useState(false);
  const ids = { subject: useId(), payload: useId(), only: useId() };

  const trace = useMutation({
    mutationFn: () =>
      natsApi.traceMessage({
        subject: subject.trim(),
        payload,
        headers: toHeaderObject(headers),
        deliver: !traceOnly,
      }),
    onError: (e) => showErrorToast('trace the message', e),
  });
  const r = trace.data;

  return (
    <div className="space-y-4 p-4 sm:p-6">
      <PageIntro description="Follow a test message through servers, routes, gateways, leaf nodes, account imports and streams. Each server on the path reports what it did with it." />
      <Gate feature="trace">
        <form
          className="space-y-3 rounded-lg border bg-card p-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (traceOnly) trace.mutate();
            else setConfirm(true);
          }}
        >
          <div>
            <label
              htmlFor={ids.subject}
              className="mb-1 block text-sm font-medium"
            >
              Subject
            </label>
            <AutocompleteInput
              id={ids.subject}
              value={subject}
              onChange={setSubject}
              suggestions={suggestions}
              placeholder="e.g., orders.eu.created"
            />
          </div>
          <div>
            <label
              htmlFor={ids.payload}
              className="mb-1 block text-sm font-medium"
            >
              Payload (optional)
            </label>
            <Textarea
              id={ids.payload}
              value={payload}
              onChange={(e) => setPayload(e.target.value)}
              rows={3}
              className="font-mono"
            />
          </div>
          <HeadersEditor headers={headers} onChange={setHeaders} />
          <div className="flex items-center gap-2 text-sm">
            <input
              id={ids.only}
              type="checkbox"
              checked={traceOnly}
              onChange={(e) => setTraceOnly(e.target.checked)}
            />
            <label htmlFor={ids.only}>
              Trace only: the message is not delivered to anyone
            </label>
          </div>
          <Button type="submit" disabled={!subject.trim() || trace.isPending}>
            <Route className="size-4" aria-hidden="true" />
            {trace.isPending
              ? 'Tracing…'
              : traceOnly
                ? 'Trace'
                : 'Send and trace'}
          </Button>
        </form>
      </Gate>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title="Send a real message?"
        confirmLabel="Send and trace"
        onConfirm={() => trace.mutate()}
        description={
          <p>
            "Trace only" is off, so subscribers on{' '}
            <strong>{subject.trim()}</strong> get this message for real and
            streams store it.
          </p>
        }
      />
      {r &&
        (r.hops.length === 0 ? (
          <EmptyState title="No trace report" description={r.summary} />
        ) : (
          <section aria-label="Trace result" className="space-y-3">
            <p
              className={cn(
                'rounded-lg p-3 text-sm font-medium',
                r.delivered || r.stored?.length
                  ? 'bg-success/10 text-success'
                  : 'bg-warning/10 text-warning'
              )}
            >
              {r.summary}
            </p>
            <Timeline r={r} />
          </section>
        ))}
    </div>
  );
}
