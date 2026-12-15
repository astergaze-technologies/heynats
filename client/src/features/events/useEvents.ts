import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { useConnectionStatus } from '@/features/connection/useNATS';
import { type EventList, type NatsEvent, natsApi } from '@/lib/api';
import { useEventSources } from '@/lib/useEventSources';

const eventsKey = ['events'];

/** The newest 1000 events; the poll also catches up on any live event dropped. */
export function useEvents() {
  const { data: status } = useConnectionStatus();
  return useQuery({
    queryKey: eventsKey,
    queryFn: natsApi.getEvents,
    enabled: !!status?.connected,
    refetchInterval: 10_000,
    retry: false,
  });
}

/** Appends live events to the cached list while mounted; returns whether the stream is open. */
export function useLiveEvents() {
  const qc = useQueryClient();
  const { open } = useEventSources();
  const [live, setLive] = useState(false);
  useEffect(() => {
    open('events', '/api/nats/events/live', {
      onOpen: () => setLive(true),
      onMessage: (e: NatsEvent) =>
        qc.setQueryData<EventList>(eventsKey, (old) =>
          old && (old.events[old.events.length - 1]?.id ?? 0) < e.id
            ? { ...old, events: [...old.events.slice(-999), e] }
            : old
        ),
      onError: () => setLive(false),
    });
  }, [open, qc]);
  return live;
}

export const perMinute = (events: NatsEvent[], now = Date.now()) =>
  events.filter((e) => now - Date.parse(e.time) < 60_000).length;
