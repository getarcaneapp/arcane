import { z } from 'zod/v4';

import { m } from '#lib/paraglide/messages.js';

const MAX_PORT = 65535;

/** A port typed as text. Empty is allowed; the form decides whether it is required. */
export function portText(min: 0 | 1) {
	return z
		.string()
		.trim()
		.refine((value) => value === '' || (/^\d+$/.test(value) && Number(value) >= min && Number(value) <= MAX_PORT), {
			error: () => m.whole_number_range({ min, max: MAX_PORT })
		});
}
