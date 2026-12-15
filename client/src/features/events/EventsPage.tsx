import { Pause, Play } from 'lucide-react';
import { useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { JsonViewer } from '@/components/JsonViewer';
import { EmptyState, LoadingState, PageIntro } from '@/components/PageStates';
import { SourceBadge } from '@/components/SourceBadge';
import { Button } from '@/components/ui/button';
import type { NatsEvent } from '@/lib/api';
import { cn } from '@/lib/utils';
import { perMinute, useEvents, useLiveEvents } from './useEvents';

const FILTERS = ['type', 'server', 'account', 'stream'] as const;

export function EventRow({ e }: { e: NatsEvent }) {
  const meta = [
    e.server,
    e.account && `account ${e.account}`,
    e.stream && [e.stream, e.consumer].filter(Boolean).join('/'),
  ].filter(Boolean);
  return (
    <div className="py-2">
      <div className="flex flex-wrap items-baseline gap-x-2 text-sm">
        <time
          dateTime={e.time}
          className="font-mono text-xs text-muted-foreground"
        >
          {new Date(e.time).toLocaleTimeString()}
        </time>
        <span
          className={cn(
            'rounded-full px-2 py-0.5 font-mono text-xs',
            /max_deliveries|terminated|quorum_lost|disconnect|shutdown|out_of/.test(
              e.type
            )
              ? 'bg-warning/10 text-warning'
              : 'bg-muted text-muted-foreground'
          )}
        >
          {e.type}
        </span>
        <span>{e.summary}</span>
      </div>
      {meta.length > 0 && (
        <p className="text-xs text-muted-foreground">{meta.join(' · ')}</p>
      )}
    </div>
  );
}

export function EventsPage() {
  const { data, isLoading, error } = useEvents();
  const live = useLiveEvents();
  const [params, setParams] = useSearchParams();
  const [frozen, setFrozen] = useState<NatsEvent[] | null>(null);

  if (isLoading) return <LoadingState label="Loading events…" />;
  if (error) {
    return (
      <div className="p-4 sm:p-6">
        <EmptyState
          tone="error"
          title="Couldn't load events"
          description={error.message}
        />
      </div>
    );
  }

  const all = data?.events ?? [];
  const shown = (frozen ?? all)
    .filter((e) =>
      FILTERS.every((f) => !params.get(f) || e[f] === params.get(f))
    )
    .reverse();
  const lastFrozen = frozen?.[frozen.length - 1]?.id ?? 0;
  const waiting = frozen ? all.filter((e) => e.id > lastFrozen).length : 0;
  const setFilter = (f: string, v: string) =>
    setParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (v) next.set(f, v);
        else next.delete(f);
        return next;
      },
      { replace: true }
    );

  return (
    <div className="p-4 sm:p-6">
      <PageIntro
        description={
          data?.source === 'system'
            ? 'Clients connecting and disconnecting, servers shutting down, and JetStream advisories from the account you connected with. The last 10,000 since HeyNATS connected.'
            : 'JetStream advisories from your account: streams and consumers changing, leader elections, messages hitting max deliveries. Client and server events need the system account.'
        }
        actions={
          <>
            {data && <SourceBadge source={data.source} />}
            <span className="text-xs text-muted-foreground">
              {live ? 'live' : 'refreshing every 10s'} · {perMinute(all)}/min
            </span>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setFrozen(frozen ? null : all)}
            >
              {frozen ? (
                <>
                  <Play className="size-3.5" aria-hidden="true" />
                  Resume{waiting > 0 && ` (${waiting} new)`}
                </>
              ) : (
                <>
                  <Pause className="size-3.5" aria-hidden="true" />
                  Pause
                </>
              )}
            </Button>
          </>
        }
      />
      <div className="mb-3 flex flex-wrap gap-2">
        {FILTERS.map((f) => {
          const values = [
            ...new Set(all.map((e) => e[f]).filter(Boolean)),
          ].sort();
          const current = params.get(f) ?? '';
          if (current && !values.includes(current)) values.push(current);
          return (
            <select
              key={f}
              aria-label={`Filter by ${f}`}
              value={current}
              onChange={(e) => setFilter(f, e.target.value)}
              className="h-8 rounded-md border border-input bg-background px-2 text-sm"
            >
              <option value="">Any {f}</option>
              {values.map((v) => (
                <option key={v} value={v}>
                  {v}
                </option>
              ))}
            </select>
          );
        })}
      </div>
      {shown.length === 0 ? (
        <EmptyState
          title={all.length ? 'No events match these filters' : 'No events yet'}
          description="Events show up here as they happen."
        />
      ) : (
        <ul className="divide-y rounded-lg border bg-card px-4">
          {shown.map((e) => (
            <EventDetails key={e.id} e={e} />
          ))}
        </ul>
      )}
    </div>
  );
}

function EventDetails({ e }: { e: NatsEvent }) {
  return (
    <li>
      {e.raw ? (
        <details>
          <summary className="cursor-pointer list-none">
            <EventRow e={e} />
          </summary>
          <div className="pb-2">
            <JsonViewer data={e.raw} />
          </div>
        </details>
      ) : (
        <EventRow e={e} />
      )}
    </li>
  );
}
