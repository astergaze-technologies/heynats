import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, Send, Trash2 } from 'lucide-react';
import { type ReactNode, useId, useState } from 'react';
import { ConfirmDialog } from '@/components/ConfirmDialog';
import { JsonViewer } from '@/components/JsonViewer';
import { EmptyState, LoadingState, PageIntro } from '@/components/PageStates';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { useConnectionStatus } from '@/features/connection/useNATS';
import {
  type DeadLetter,
  type DeadLetterList,
  type MsgOpResult,
  type MsgRef,
  natsApi,
} from '@/lib/api';
import { showErrorToast, showSuccessToast } from '@/lib/error-utils';
import { formatBytes } from '@/lib/format';
import { isValidJSON } from '@/lib/json';
import { cn } from '@/lib/utils';

const MAX_SELECTED = 100;
const key = (d: MsgRef) => `${d.stream}/${d.seq}`;

function useDeadLetters() {
  const { data: status } = useConnectionStatus();
  return useQuery({
    queryKey: ['dead-letters'],
    queryFn: natsApi.getDeadLetters,
    enabled: !!status?.connected,
    refetchInterval: 10_000,
    retry: false,
  });
}

function Inspector({ d }: { d: DeadLetter }) {
  if (d.gone) {
    return (
      <p className="text-sm text-muted-foreground">
        Message {d.seq} is no longer in {d.stream} (removed by limits, retention
        or a delete).
      </p>
    );
  }
  return (
    <div className="space-y-2 text-sm">
      <p className="font-mono">{d.subject}</p>
      {d.headers && (
        <dl className="grid grid-cols-[auto_1fr] gap-x-3 font-mono text-xs">
          {Object.entries(d.headers).map(([k, v]) => (
            <div key={k} className="contents">
              <dt className="text-muted-foreground">{k}</dt>
              <dd className="break-all">{v}</dd>
            </div>
          ))}
        </dl>
      )}
      {d.data && !d.truncated && isValidJSON(d.data) ? (
        <JsonViewer data={JSON.parse(d.data)} />
      ) : (
        <pre className="max-h-80 overflow-auto rounded-md bg-muted p-3 text-xs whitespace-pre-wrap break-all">
          {d.data || '(empty payload)'}
        </pre>
      )}
      {d.truncated && (
        <p className="text-xs text-muted-foreground">Showing the first 4 KB.</p>
      )}
    </div>
  );
}

function CaptureButton({ capture }: { capture: DeadLetterList['capture'] }) {
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);
  const create = useMutation({
    mutationFn: natsApi.captureDeadLetters,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['dead-letters'] });
      showSuccessToast(
        'Capturing dead letters',
        `Stream ${capture.name} created.`
      );
    },
    onError: (e) => showErrorToast('create the capture stream', e),
  });
  const days = Math.round(capture.max_age / 86_400e9);
  return (
    <>
      <Button
        size="sm"
        variant="outline"
        onClick={() => setOpen(true)}
        disabled={create.isPending}
      >
        <Archive className="size-3.5" aria-hidden="true" />
        Capture history
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title="Capture dead-letter history?"
        confirmLabel="Create stream"
        onConfirm={() => create.mutate()}
        description={
          <div className="space-y-2">
            <p>
              This writes to the cluster: it creates stream{' '}
              <strong>{capture.name}</strong> in your account, storing
            </p>
            <ul className="list-disc pl-5 font-mono text-xs">
              {capture.subjects.map((s) => (
                <li key={s}>{s}</li>
              ))}
            </ul>
            <p>
              kept {days} days, up to {formatBytes(capture.max_bytes)}. History
              then survives HeyNATS restarts and covers time it wasn't running.
            </p>
          </div>
        }
      />
    </>
  );
}

type Action = 'republish' | 'delete';

function BulkActions({
  selected,
  onDone,
}: {
  selected: DeadLetter[];
  onDone: () => void;
}) {
  const qc = useQueryClient();
  const [action, setAction] = useState<Action | null>(null);
  const [subject, setSubject] = useState('');
  const subjectId = useId();
  const refs = selected.map(({ stream, seq }) => ({ stream, seq }));
  const run = useMutation({
    mutationFn: (a: Action): Promise<MsgOpResult> =>
      a === 'delete'
        ? natsApi.deleteDeadLetters(refs)
        : natsApi.republishDeadLetters(refs, subject.trim() || undefined),
    onSuccess: (r, a) => {
      qc.invalidateQueries({ queryKey: ['dead-letters'] });
      const verb = a === 'delete' ? 'Deleted' : 'Republished';
      if (r.failed.length) {
        showErrorToast(
          `${a} ${r.failed.length} of ${refs.length}`,
          new Error(r.failed.map((f) => `${key(f)}: ${f.error}`).join('; '))
        );
      } else {
        showSuccessToast(`${verb} ${r.done} message${r.done === 1 ? '' : 's'}`);
      }
      onDone();
    },
    onError: (e, a) => showErrorToast(`${a} messages`, e),
  });
  const n = selected.length;
  const tooMany = n > MAX_SELECTED;
  const what = `${n} message${n === 1 ? '' : 's'}`;
  const descriptions: Record<Action, ReactNode> = {
    republish: (
      <div className="space-y-2">
        <p>
          Publishes {what} again
          {subject.trim() ? '' : ' to their original subjects'}, with their
          headers (except Nats-*), so consumers get them again.
        </p>
        <label htmlFor={subjectId} className="block text-xs">
          Republish to another subject (optional)
        </label>
        <Input
          id={subjectId}
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
          placeholder="original subject"
          className="font-mono"
        />
      </div>
    ),
    delete: (
      <p>
        Removes {what} from their streams for good. Consumers that haven't
        processed them yet won't get them.
      </p>
    ),
  };
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      <span className="text-muted-foreground">
        {n} selected{tooMany && ` (at most ${MAX_SELECTED} at once)`}
      </span>
      <Button
        size="sm"
        variant="outline"
        disabled={!n || tooMany || run.isPending}
        onClick={() => setAction('republish')}
      >
        <Send className="size-3.5" aria-hidden="true" />
        Republish
      </Button>
      <Button
        size="sm"
        variant="outline"
        disabled={!n || tooMany || run.isPending}
        onClick={() => setAction('delete')}
      >
        <Trash2 className="size-3.5" aria-hidden="true" />
        Delete
      </Button>
      {action && (
        <ConfirmDialog
          open
          onOpenChange={(o) => !o && setAction(null)}
          title={action === 'delete' ? `Delete ${what}?` : `Republish ${what}?`}
          confirmLabel={action === 'delete' ? 'Delete' : 'Republish'}
          destructive={action === 'delete'}
          onConfirm={() => run.mutate(action)}
          description={descriptions[action]}
        />
      )}
    </div>
  );
}

export function DeadLettersPage() {
  const { data, isLoading, error } = useDeadLetters();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [inspect, setInspect] = useState<string | null>(null);

  if (isLoading) return <LoadingState label="Loading dead letters…" />;
  if (error) {
    return (
      <div className="p-4 sm:p-6">
        <EmptyState
          tone="error"
          title="Couldn't load dead letters"
          description={error.message}
        />
      </div>
    );
  }
  if (!data) return null;

  const items = data.items;
  // One row per consumer that gave up, so the same message can show twice.
  const picked = items.filter(
    (d, i) =>
      selected.has(key(d)) && items.findIndex((x) => key(x) === key(d)) === i
  );
  const inspected = items.find((d) => key(d) === inspect);
  const toggle = (k: string) =>
    setSelected((s) => {
      const next = new Set(s);
      if (next.has(k)) next.delete(k);
      else next.add(k);
      return next;
    });

  return (
    <div className="space-y-4 p-4 sm:p-6">
      <PageIntro
        description={
          data.captured
            ? 'Messages consumers gave up on (max deliveries or terminated), from the HEYNATS_DLQ stream.'
            : 'Messages consumers gave up on (max deliveries or terminated), only since HeyNATS started listening.'
        }
        actions={!data.captured && <CaptureButton capture={data.capture} />}
      />
      {items.length === 0 ? (
        <EmptyState
          title="No dead letters"
          description="No consumer has given up on a message."
        />
      ) : (
        <>
          <BulkActions
            selected={picked}
            onDone={() => setSelected(new Set())}
          />
          <div className="overflow-x-auto rounded-lg border bg-card">
            <table className="w-full text-sm">
              <thead className="text-left text-xs text-muted-foreground">
                <tr className="border-b">
                  <th className="p-2">
                    <span className="sr-only">Select</span>
                  </th>
                  <th className="p-2">Time</th>
                  <th className="p-2">Stream</th>
                  <th className="p-2">Consumer</th>
                  <th className="p-2">Seq</th>
                  <th className="p-2">Subject</th>
                  <th className="p-2">Deliveries</th>
                  <th className="p-2">Reason</th>
                </tr>
              </thead>
              <tbody>
                {items.map((d) => {
                  const k = key(d);
                  return (
                    <tr
                      key={d.id}
                      className={cn(
                        'cursor-pointer border-b last:border-0 hover:bg-muted',
                        inspect === k && 'bg-muted'
                      )}
                      onClick={() => setInspect(inspect === k ? null : k)}
                    >
                      <td className="p-2">
                        <input
                          type="checkbox"
                          aria-label={`Select ${k}`}
                          checked={selected.has(k)}
                          disabled={d.gone}
                          onClick={(e) => e.stopPropagation()}
                          onChange={() => toggle(k)}
                        />
                      </td>
                      <td className="p-2 font-mono text-xs">
                        {new Date(d.time).toLocaleString()}
                      </td>
                      <td className="p-2">{d.stream}</td>
                      <td className="p-2">{d.consumer}</td>
                      <td className="p-2 font-mono">{d.seq}</td>
                      <td className="p-2 font-mono">
                        {d.gone ? (
                          <span className="text-muted-foreground">
                            no longer in stream
                          </span>
                        ) : (
                          d.subject
                        )}
                      </td>
                      <td className="p-2">{d.deliveries ?? '—'}</td>
                      <td className="p-2">{d.reason}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {inspected && (
            <section
              className="rounded-lg border bg-card p-4"
              aria-label="Message"
            >
              <Inspector d={inspected} />
            </section>
          )}
        </>
      )}
    </div>
  );
}
