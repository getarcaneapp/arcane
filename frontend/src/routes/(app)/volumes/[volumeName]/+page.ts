import { m } from '#lib/paraglide/messages.js';
import { volumeDetailQuery } from '#lib/query/volumes.js';
import { throwPageLoadError } from '#lib/utils/api.js';
import { resolveDetailEnvironmentId } from '#lib/utils/environments.js';
import { tryCatch } from '#lib/utils/try-catch.js';

import type { PageLoad } from './$types';

export const load: PageLoad = async ({ params, parent, url }) => {
	const { queryClient } = await parent();
	const envId = await resolveDetailEnvironmentId(url);

	const volume = await tryCatch(queryClient.query(volumeDetailQuery(envId, params.volumeName)));
	if (volume.error !== null) {
		throwPageLoadError(volume.error, m.failed_to_load_volume_details());
	}

	const { containers, containerNames } = volume.data;
	return {
		envId,
		volume: volume.data,
		containersDetailed: (containers ?? []).map((id) => ({ id, name: containerNames?.[id] || id.substring(0, 12) }))
	};
};
