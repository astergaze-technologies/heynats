import { useMutation } from '@tanstack/react-query';
import { Gauge, Square } from 'lucide-react';
import { useEffect, useId, useRef, useState } from 'react';
import { ConfirmDialog } from '@/components/ConfirmDialog';
import { PageIntro } from '@/components/PageStates';
import { StatsCard } from '@/components/StatsCard';
import { AutocompleteInput } from '@/components/ui/autocomplete-input';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { useSubjectSuggestions } from '@/features/subjects/useSubjectSuggestions';
import {
  natsApi,
  type ProbeKind,
  type ProbeRequest,
  type ProbeResult,
} from '@/lib/api';
import { showErrorToast } from '@/lib/error-utils';
import { cn } from '@/lib/utils';

const KINDS: { value: ProbeKind; label: string; help: string }[] = [
  {
    value: 'request',
    label: 'Request/reply',
    help: 'Sends requests and times each reply.',
  },
  {
    value: 'publish',
    label: 'Publish round trip',
    help: 'Publishes to a private subject and times until the same connection receives it.',
  },
  {
    value: 'jetstream',
    label: 'JetStream publish ack',
    help: 'Publishes to a stream and times the acknowledgement. Writes data.',
  },
];

const fmtMs = (n: number) => `${n.toFixed(n < 10 ? 2 : 1)} ms`;

function Histogram({ r }: { r: ProbeResult }) {
  const top = Math.max(1, ...r.histogram.map((b) => b.count));
  return (
    <figure className="rounded-lg border bg-card p-4">
      <figcaption className="mb-2 text-sm font-medium">Distribution</figcaption>
      <ul className="space-y-1 text-xs">
        {r.histogram.map((b, i) => (
          <li key={b.up_to_ms} className="flex items-center gap-2">
            <span className="w-28 shrink-0 text-right font-mono text-muted-foreground">
              {i === 0 ? '≤' : '…'} {fmtMs(b.up_to_ms)}
            </span>
            <span
              className="h-3 rounded-sm bg-primary"
              style={{
                width: `${(b.count / top) * 100}%`,
                minWidth: b.count ? 2 : 0,
              }}
            />
            <span className="font-mono">{b.count}</span>
          </li>
        ))}
      </ul>
    </figure>
  );
}

function Results({ r }: { r: ProbeResult }) {
  const errors = Object.entries(r.errors);
  return (
    <section aria-label="Probe result" className="space-y-3">
      <p className="text-sm text-muted-foreground">
        Measured from the HeyNATS host: {r.ok} of {r.sent} succeeded in{' '}
        {(r.took_ms / 1000).toFixed(1)}s{r.cancelled && ' (stopped early)'}.
      </p>
      {r.ok > 0 && (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <StatsCard title="p50" value={fmtMs(r.p50_ms)} />
            <StatsCard title="p90" value={fmtMs(r.p90_ms)} />
            <StatsCard title="p99" value={fmtMs(r.p99_ms)} />
            <StatsCard title="Max" value={fmtMs(r.max_ms)} />
          </div>
          <Histogram r={r} />
        </>
      )}
      {errors.length > 0 && (
        <div className="rounded-lg border border-destructive/30 bg-destructive/10 p-4 text-sm text-destructive">
          <p className="font-medium">Errors</p>
          <ul className="mt-1">
            {errors.map(([kind, n]) => (
              <li key={kind}>
                {kind}: {n}
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}

export function ProbesPage() {
  const suggestions = useSubjectSuggestions();
  const id = useId();
  const [kind, setKind] = useState<ProbeKind>('request');
  const [subject, setSubject] = useState('');
  const [payload, setPayload] = useState('');
  const [count, setCount] = useState(100);
  const [concurrency, setConcurrency] = useState(1);
  const [timeoutMs, setTimeoutMs] = useState(1000);
  const [temp, setTemp] = useState(true);
  const [confirm, setConfirm] = useState(false);
  const abort = useRef<AbortController | null>(null);
  // Leaving the page stops the run on the server too.
  useEffect(() => () => abort.current?.abort(), []);

  const run = useMutation({
    mutationFn: (req: ProbeRequest) => {
      abort.current = new AbortController();
      return natsApi.runProbe(req, abort.current.signal);
    },
    onError: (e) => {
      if (!abort.current?.signal.aborted) showErrorToast('run the probe', e);
    },
  });
  const needsSubject = kind === 'request' || (kind === 'jetstream' && !temp);
  const start = () =>
    run.mutate({
      kind,
      subject: needsSubject ? subject.trim() : undefined,
      payload,
      count,
      concurrency,
      timeout_ms: timeoutMs,
      temp_stream: kind === 'jetstream' && temp,
    });

  const num = (
    label: string,
    value: number,
    set: (n: number) => void,
    max: number
  ) => (
    <div>
      <label
        htmlFor={`${id}-${label}`}
        className="mb-1 block text-sm font-medium"
      >
        {label}
      </label>
      <Input
        id={`${id}-${label}`}
        type="number"
        min={1}
        max={max}
        value={value}
        onChange={(e) =>
          set(Math.min(max, Math.max(1, Number(e.target.value) || 1)))
        }
      />
    </div>
  );

  return (
    <div className="space-y-4 p-4 sm:p-6">
      <PageIntro description="Measures latency from the HeyNATS host to the cluster. One probe runs at a time per connection, up to 1,000 operations and 60 seconds." />
      <form
        className="space-y-3 rounded-lg border bg-card p-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (kind === 'jetstream') setConfirm(true);
          else start();
        }}
      >
        <fieldset>
          <legend className="mb-1 text-sm font-medium">Probe</legend>
          <div className="flex flex-wrap gap-2">
            {KINDS.map((k) => (
              <label
                key={k.value}
                className={cn(
                  'cursor-pointer rounded-md border px-3 py-1.5 text-sm',
                  kind === k.value
                    ? 'border-primary bg-primary/5 text-primary'
                    : 'hover:bg-muted'
                )}
              >
                <input
                  type="radio"
                  name={`${id}-kind`}
                  value={k.value}
                  checked={kind === k.value}
                  onChange={() => setKind(k.value)}
                  className="sr-only"
                />
                {k.label}
              </label>
            ))}
          </div>
          <p className="mt-1 text-xs text-muted-foreground">
            {KINDS.find((k) => k.value === kind)?.help}
          </p>
        </fieldset>
        {kind === 'jetstream' && (
          <div className="flex items-center gap-2 text-sm">
            <input
              id={`${id}-temp`}
              type="checkbox"
              checked={temp}
              onChange={(e) => setTemp(e.target.checked)}
            />
            <label htmlFor={`${id}-temp`}>
              Use a temporary memory stream, deleted afterwards
            </label>
          </div>
        )}
        <div className="grid gap-3 sm:grid-cols-2">
          {needsSubject && (
            <div>
              <label
                htmlFor={`${id}-subject`}
                className="mb-1 block text-sm font-medium"
              >
                Subject
              </label>
              <AutocompleteInput
                id={`${id}-subject`}
                value={subject}
                onChange={setSubject}
                suggestions={suggestions}
                placeholder={
                  kind === 'request'
                    ? 'e.g., billing.quote'
                    : 'a subject a stream stores'
                }
              />
            </div>
          )}
          <div>
            <label
              htmlFor={`${id}-payload`}
              className="mb-1 block text-sm font-medium"
            >
              Payload (optional)
            </label>
            <Input
              id={`${id}-payload`}
              value={payload}
              onChange={(e) => setPayload(e.target.value)}
              className="font-mono"
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          {num('Count', count, setCount, 1000)}
          {num('Concurrency', concurrency, setConcurrency, 10)}
          {num('Timeout (ms)', timeoutMs, setTimeoutMs, 5000)}
        </div>
        <div className="flex gap-2">
          <Button
            type="submit"
            disabled={run.isPending || (needsSubject && !subject.trim())}
          >
            <Gauge className="size-4" aria-hidden="true" />
            {run.isPending ? 'Running…' : 'Run probe'}
          </Button>
          {run.isPending && (
            <Button
              type="button"
              variant="outline"
              onClick={() => abort.current?.abort()}
            >
              <Square className="size-4" aria-hidden="true" />
              Cancel
            </Button>
          )}
        </div>
      </form>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title="Write test messages to JetStream?"
        confirmLabel="Run probe"
        onConfirm={start}
        description={
          <p>
            {temp
              ? `Creates a temporary memory stream, publishes ${count} messages to it, then deletes it.`
              : `Publishes ${count} messages to ${subject.trim()}; the stream that stores that subject keeps them.`}
          </p>
        }
      />
      {run.data && <Results r={run.data} />}
      {run.isError && abort.current?.signal.aborted && (
        <p className="text-sm text-muted-foreground">Probe cancelled.</p>
      )}
    </div>
  );
}
