import { useContext } from 'react';
import { QueryClientContext, useQuery } from '@tanstack/react-query';

import { queryClient } from '@/queryClient';
import { HttpUtil } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';
import { keys } from '@/api/queryKeys';
import { DefaultsPayloadSchema, type DefaultsPayload } from '@/schemas/defaults';

export async function fetchDefaultSettings(): Promise<DefaultsPayload> {
  const msg = await HttpUtil.post('/panel/api/setting/defaultSettings', undefined, { silent: true });
  if (!msg?.success) throw new Error(msg?.msg || 'Failed to fetch defaults');
  const validated = parseMsg(msg, DefaultsPayloadSchema, 'setting/defaultSettings');
  return validated.obj ?? {};
}

// Several panel surfaces need small parts of this payload (calendar, list
// defaults, dashboard controls). One cache entry deduplicates the initial
// request when those surfaces mount together and retains the stable settings
// for the rest of the tab session.
export function useDefaultSettings() {
  // Small form-only components are also rendered in isolation by downstream
  // integrations. Use the panel client when no provider surrounds them, while
  // normal application routes always use their nearest QueryClientProvider.
  const providerClient = useContext(QueryClientContext);
  return useQuery({
    queryKey: keys.settings.defaults(),
    queryFn: fetchDefaultSettings,
    staleTime: Infinity,
  }, providerClient ?? queryClient);
}
