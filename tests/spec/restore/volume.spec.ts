import { expect, test, type Page } from '../../fixtures/test.fixture';
import {
	createVolumeViaApi,
	readApiData,
	removeApiResource,
	removeVolumeViaApi
} from '../../utils/fetch.util';
import {
	createBackupViaApi,
	createDestinationViaApi,
	deleteDestinationViaApi,
	listBackups,
	mutate,
	pick,
	readManifest,
	requestWithTransientRetry,
	seedFixture,
	waitForBackup,
	withoutMtime,
	type Manifest
} from '../../utils/backup.util';

type BrowseEntry = { path: string; name: string; isDirectory: boolean };

function rootListing(manifest: Manifest) {
	return Object.entries(manifest)
		.filter(([entry]) => entry !== '.' && entry.split('/').length === 2)
		.map(([entry, { type }]) => ({ path: entry.slice(2), isDirectory: type === 'dir' }))
		.sort((a, b) => a.path.localeCompare(b.path));
}

function withoutRoot(manifest: Manifest) {
	return Object.fromEntries(Object.entries(manifest).filter(([entry]) => entry !== '.'));
}

test.describe('Volume backup and restore', () => {
	async function browse(page: Page, backupId: string, folder: string) {
		const entries = await readApiData<BrowseEntry[]>(
			await requestWithTransientRetry(() =>
				page.request.get(`/api/agents/0/volumes/backups/${backupId}/files/browse`, {
					params: { path: folder, limit: '100' }
				})
			),
			`Browse ${backupId}:${folder}`
		);
		return entries
			.map(({ path: entry, isDirectory }) => ({ path: entry, isDirectory }))
			.sort((a, b) => a.path.localeCompare(b.path));
	}

	async function restore(
		page: Page,
		volume: string,
		backupId: string,
		selection?: Record<string, unknown>
	) {
		const action = selection ? 'restorefiles' : 'restore';
		const response = await requestWithTransientRetry(() =>
			page.request.post(
				`/api/agents/0/volumes/${encodeURIComponent(volume)}/backups/${backupId}?action=${action}`,
				{ data: selection ?? {}, timeout: 180_000 }
			)
		);
		expect(response.status(), await response.text()).toBe(200);
	}

	async function removeWithBackups(page: Page, volume: string) {
		for (const backup of await listBackups(page, volume)) {
			await removeApiResource(page, `/api/agents/0/volumes/backups/${backup.id}`);
		}
		await removeVolumeViaApi(page, volume);
	}

	test(
		'restores selected files and folders, then the whole volume, from a local backup',
		{ timeout: 300_000 },
		async ({ page }) => {
			const volume = `e2e-restore-local-${Date.now()}`;
			await createVolumeViaApi(page, volume);
			try {
				seedFixture(volume);
				const original = readManifest(volume);
				const created = await createBackupViaApi(page, volume, { destination: 'local' });
				const backup = await waitForBackup(page, volume, created.id);
				expect(backup.localSnapshotId).toBeTruthy();

				expect(await browse(page, backup.id, '')).toEqual(rootListing(original));
				expect(await browse(page, backup.id, 'glob[1]')).toEqual([
					{ path: 'glob[1]/star*?.txt', isDirectory: false }
				]);

				const mutated = mutate(volume);
				expect(mutated).not.toEqual(original);

				const selected = ['./text.txt', './glob[1]', './dir'];
				await restore(page, volume, backup.id, {
					paths: ['text.txt', 'glob[1]', 'dir'],
					selectAll: false
				});
				const afterSelection = readManifest(volume);
				expect(withoutMtime(pick(afterSelection, selected), ['./glob[1]', './dir'])).toEqual(
					withoutMtime(pick(original, selected), ['./glob[1]', './dir'])
				);
				const untouched = ['./bin.dat', './extra.txt', './rel-link'];
				expect(pick(afterSelection, untouched)).toEqual(pick(mutated, untouched));

				await restore(page, volume, backup.id);
				expect(withoutMtime(readManifest(volume), ['.'])).toEqual(withoutMtime(original, ['.']));
			} finally {
				await removeWithBackups(page, volume);
			}
		}
	);

	test(
		'downloads a backup and restores the archive into another volume',
		{ timeout: 300_000 },
		async ({ page }) => {
			const volume = `e2e-restore-archive-${Date.now()}`;
			const copy = `${volume}-copy`;
			await createVolumeViaApi(page, volume);
			await createVolumeViaApi(page, copy);
			try {
				seedFixture(volume);
				const original = readManifest(volume);
				const created = await createBackupViaApi(page, volume, { destination: 'local' });
				const backup = await waitForBackup(page, volume, created.id);

				const download = await page.request.get(
					`/api/agents/0/volumes/backups/${backup.id}/download`,
					{ timeout: 180_000 }
				);
				expect(download.status()).toBe(200);
				const archive = await download.body();

				const session = await readApiData<{ id: string; chunkSize: number; totalChunks: number }>(
					await page.request.post('/api/agents/0/uploads/volume-backup', {
						data: { filename: `${backup.id}.tar.gz`, size: archive.length, target: copy }
					}),
					'Create upload session'
				);
				for (let index = 0; index < session.totalChunks; index++) {
					const uploaded = await page.request.put(
						`/api/agents/0/uploads/volume-backup/${session.id}/chunks/${index}`,
						{
							data: archive.subarray(index * session.chunkSize, (index + 1) * session.chunkSize),
							headers: { 'Content-Type': 'application/octet-stream' }
						}
					);
					expect(uploaded.status(), await uploaded.text()).toBe(200);
				}
				const restored = await page.request.post(
					`/api/agents/0/volumes/${encodeURIComponent(copy)}/backups/upload`,
					{ data: { uploadId: session.id }, timeout: 180_000 }
				);
				expect(restored.status(), await restored.text()).toBe(200);

				expect(withoutRoot(readManifest(copy))).toEqual(withoutRoot(original));
			} finally {
				await removeWithBackups(page, volume);
				await removeWithBackups(page, copy);
			}
		}
	);

	test(
		'restores search matches, then the whole volume, from an S3 backup',
		{ timeout: 300_000 },
		async ({ page }) => {
			const volume = `e2e-restore-s3-${Date.now()}`;
			const destination = await createDestinationViaApi(page);
			await createVolumeViaApi(page, volume);
			try {
				seedFixture(volume);
				const original = readManifest(volume);
				const created = await createBackupViaApi(page, volume, {
					destination: 's3',
					s3DestinationId: destination.id
				});
				const backup = await waitForBackup(page, volume, created.id);
				expect(backup.destination).toBe('s3');
				expect(backup.format).toBe('rustic');
				expect(backup.remoteSnapshotId).toBeTruthy();
				expect(backup.localSnapshotId ?? '').toBe('');
				const files = await requestWithTransientRetry(() =>
					page.request.get(`/api/agents/0/volumes/backups/${backup.id}/files`)
				);
				expect(files.status(), await files.text()).toBe(200);
				expect(JSON.stringify((await files.json())?.data ?? [])).toContain('text.txt');

				const mutated = mutate(volume);
				await restore(page, volume, backup.id, { selectAll: true, search: 'star' });
				const afterSearch = readManifest(volume);
				expect(afterSearch['./glob[1]/star*?.txt']).toEqual(original['./glob[1]/star*?.txt']);
				const untouched = ['./text.txt', './extra.txt', './bin.dat'];
				expect(pick(afterSearch, untouched)).toEqual(pick(mutated, untouched));

				await restore(page, volume, backup.id);
				expect(withoutMtime(readManifest(volume), ['.'])).toEqual(withoutMtime(original, ['.']));
			} finally {
				await removeWithBackups(page, volume);
				await deleteDestinationViaApi(page, destination.id);
			}
		}
	);
});
