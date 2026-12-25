import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';

/** Agents can enroll under a hostname longer than the limit, so an environment's saved name stays valid. */
export function environmentNameSchema(savedName?: () => string) {
	return z
		.string()
		.trim()
		.min(1, { error: () => m.environments_name_required() })
		.refine((name) => name.length <= 25 || name === savedName?.(), {
			error: () => m.environments_name_too_long()
		});
}
