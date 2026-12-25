import { z } from 'zod/v4';

import { environmentNameSchema } from '#lib/utils/environment-name.js';

export function environmentFormSchema(savedName: () => string) {
	return z.object({
		name: environmentNameSchema(savedName),
		enabled: z.boolean(),
		featureVulnerabilityManagementEnabled: z.boolean(),
		metricsEnabled: z.boolean(),
		dockerDiskUsageEnabled: z.boolean(),
		containerStatsEnabled: z.boolean(),
		featureSwarmEnabled: z.boolean()
	});
}

export type EnvironmentFormValues = z.infer<ReturnType<typeof environmentFormSchema>>;
