import { z } from 'zod';

import { PortSchema } from '@/schemas/primitives';

export const HttpOutboundSettingsSchema = z.object({
  address: z.string().min(1),
  port: PortSchema,
  user: z.string().min(1).optional(),
  pass: z.string().min(1).optional(),
});
export type HttpOutboundSettings = z.infer<typeof HttpOutboundSettingsSchema>;
