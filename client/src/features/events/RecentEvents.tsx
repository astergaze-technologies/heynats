import { useId } from 'react';
import { Link } from 'react-router-dom';
import { EventRow } from './EventsPage';
import { useEvents } from './useEvents';

/** Overview card: the five newest events, linking to the Events page. */
export function RecentEvents() {
  const { data } = useEvents();
  const headingId = useId();
  if (!data) return null;
  const recent = data.events.slice(-5).reverse();
  return (
    <section
      className="rounded-lg border bg-card p-4"
      aria-labelledby={headingId}
    >
      <div className="flex items-center gap-2">
        <h2 id={headingId} className="font-semibold">
          Recent events
        </h2>
        <Link
          to="/dashboard/events"
          className="ml-auto text-sm text-primary hover:underline"
        >
          Open events
        </Link>
      </div>
      {recent.length === 0 ? (
        <p className="mt-2 text-sm text-muted-foreground">
          No events since HeyNATS connected.
        </p>
      ) : (
        <ul className="mt-1 divide-y">
          {recent.map((e) => (
            <li key={e.id}>
              <EventRow e={e} />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
