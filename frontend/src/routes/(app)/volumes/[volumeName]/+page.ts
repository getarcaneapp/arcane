import { m } from '#lib/paraglide/messages.js';
import { containerDetailQuery } from '#lib/query/containers.js';
import { volumeDetailQuery } from '#lib/query/volumes.js';
import { environmentStore, LOCAL_DOCKER_ENVIRONMENT_ID } from '#lib/stores/environment.store.svelte.js';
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

	const ids = volume.data.containers ?? [];
	const { containerNames } = volume.data;
	// Updated agents omit the map when none of the attached containers are readable.
	const needsLookup =
		containerNames === undefined &&
		envId !== LOCAL_DOCKER_ENVIRONMENT_ID &&
		!environmentStore.available
			.find((env) => env.id === envId)
			?.agentCapabilities?.includes('volume-container-names-v1');
	const containersDetailed = needsLookup
		? await Promise.all(
				ids.map(async (id) => {
					const { data } = await tryCatch(queryClient.query(containerDetailQuery(envId, id)));
					const containerId = data?.id || id;
					return { id: containerId, name: data?.name || containerId.substring(0, 12) };
				})
			)
		: ids.map((id) => ({ id, name: containerNames?.[id] || id.substring(0, 12) }));

	return { envId, volume: volume.data, containersDetailed };
};
