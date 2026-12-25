import { resolve } from '$app/paths';
import { redirect } from '@sveltejs/kit';

import type { PageLoad } from './$types';

// Ports moved under /networks/ports; keep old bookmarks working.
export const load: PageLoad = ({ url }) => {
	redirect(301, `${resolve('/(app)/networks/ports')}${url.search}`);
};
