import { resolve } from '$app/paths';
import { redirect } from '@sveltejs/kit';

import type { PageLoad } from './$types';

// Variables moved to /variables; keep old bookmarks working.
export const load: PageLoad = ({ url }) => {
	redirect(301, `${resolve('/(app)/variables')}${url.search}`);
};
