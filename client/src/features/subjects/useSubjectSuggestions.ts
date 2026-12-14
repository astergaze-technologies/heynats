import { useQuery } from '@tanstack/react-query';
import { natsApi } from '@/lib/api';

/** Real subjects for autocomplete: stream subjects, subscriptions and the last sample. */
export function useSubjectSuggestions(): string[] {
  const { data } = useQuery({
    queryKey: ['subjects', 'suggestions'],
    queryFn: natsApi.getSubjectSuggestions,
    staleTime: 60_000,
  });
  return data?.subjects ?? [];
}
