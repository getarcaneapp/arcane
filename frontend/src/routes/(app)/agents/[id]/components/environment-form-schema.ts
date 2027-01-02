import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';

export const environmentFormSchema = z.object({
	name: z
		.string()
		.trim()
		.min(1, { error: () => m.environments_name_required() }),
	enabled: z.boolean(),
	failover: z.boolean(),
	featureVulnerabilityManagementEnabled: z.boolean(),
	metricsEnabled: z.boolean(),
	dockerDiskUsageEnabled: z.boolean(),
	containerStatsEnabled: z.boolean(),
	featureSwarmEnabled: z.boolean()
});

export type EnvironmentFormValues = z.infer<typeof environmentFormSchema>;
