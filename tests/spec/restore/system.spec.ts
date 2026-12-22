import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { expect, test, type Page } from '../../fixtures/test.fixture';
import { readApiData, removeApiResource } from '../../utils/fetch.util';
import { composeFile } from '../../utils/report';
import {
	createDestinationViaApi,
	deleteDestinationViaApi,
	mutate,
	readManifest,
	runInSource,
	seedFixture,
	waitForCompletion,
	type FixtureSource,
	type Manifest
} from '../../utils/backup.util';

type SnapshotRecord = {
	id: string;
	status: string;
	error?: string;
	localSnapshotId?: string;
	remoteSnapshotId?: string;
};

const SYSTEM_BACKUPS_SUPPORTED = !readFileSync(composeFile, 'utf8').includes(
	'ARCANE_DATABASE_URL=postgres'
);

test.describe.skipIf(!SYSTEM_BACKUPS_SUPPORTED)('System backup and restore', () => {
	const FIXTURE = 'e2e-system-fixture';

	function dataVolume() {
		const container = execFileSync('docker', ['compose', '-f', composeFile, 'ps', '-q', 'arcane'], {
			encoding: 'utf8'
		}).trim();
		const mounts = JSON.parse(
			execFileSync('docker', ['inspect', '--format', '{{json .Mounts}}', container], {
				encoding: 'utf8'
			})
		) as { Name?: string; Destination: string }[];
		const volume = mounts.find(({ Destination }) => Destination === '/app/data')?.Name;
		expect(volume, JSON.stringify(mounts)).toBeTruthy();
		return volume as string;
	}

	function seedReadableFixture(fixture: FixtureSource) {
		seedFixture(fixture);
		runInSource(fixture, 'chmod 755 . deep');
		return readManifest(fixture);
	}

	function ownedByArcane(manifest: Manifest): Manifest {
		return Object.fromEntries(
			Object.entries(manifest).map(([entry, value]) => [
				entry,
				{
					...value,
					owner: '65532:65532',
					mode:
						value.type === 'file'
							? (Number.parseInt(value.mode, 8) & 0o1777).toString(8)
							: value.mode
				}
			])
		);
	}

	function removeFixture(volume: string) {
		runInSource(volume, `rm -rf ${FIXTURE}`);
	}

	async function ensureRecoveryKey(page: Page) {
		const policies = await page.request.get('/api/backups/policies');
		expect(policies.status(), await policies.text()).toBe(200);
		if (((await policies.json()) as { recoveryKeyStored: boolean }).recoveryKeyStored) return;
		const generated = await page.request.post('/api/backups/recovery/key?action=generate');
		expect(generated.status(), await generated.text()).toBe(200);
		const stored = await page.request.put('/api/backups/recovery/key', {
			data: { recoveryKey: ((await generated.json()) as { recoveryKey: string }).recoveryKey }
		});
		expect(stored.status(), await stored.text()).toBe(200);
	}

	async function backup(page: Page, data: Record<string, unknown>) {
		const response = await page.request.post('/api/backups', { data, timeout: 180_000 });
		expect(response.status(), await response.text()).toBe(202);
		const created = (await response.json()) as SnapshotRecord;
		return waitForCompletion(
			async () =>
				(
					await readApiData<SnapshotRecord[]>(
						await page.request.get('/api/backups', { params: { limit: '100' } }),
						'List system backups'
					)
				).find(({ id }) => id === created.id),
			'system backup'
		);
	}

	async function destinationIds(page: Page) {
		const response = await page.request
			.get('/api/backups/s3', { params: { limit: '100' }, timeout: 5_000 })
			.catch(() => undefined);
		if (!response?.ok()) return undefined;
		return ((await response.json()) as { data: { id: string }[] }).data.map(({ id }) => id);
	}

	test(
		'backs up the system locally and uploads the backup to S3',
		{ timeout: 300_000 },
		async ({ page }) => {
			const destination = await createDestinationViaApi(page);
			let backupId: string | undefined;
			try {
				await ensureRecoveryKey(page);
				const local = await backup(page, { destination: 'local' });
				backupId = local.id;
				expect(local.localSnapshotId).toBeTruthy();

				const uploaded = await page.request.post(`/api/agents/0/backups/${local.id}/upload`, {
					data: { s3DestinationId: destination.id, recoveryKey: '' },
					timeout: 180_000
				});
				expect(uploaded.status(), await uploaded.text()).toBe(200);
				const run = (await uploaded.json()) as SnapshotRecord & { destination: string };
				expect(run.remoteSnapshotId).toBeTruthy();
				expect(run.destination).toBe('local_s3');
			} finally {
				if (backupId) {
					await removeApiResource(page, `/api/agents/0/backups/${backupId}`, { data: {} });
				}
				await deleteDestinationViaApi(page, destination.id);
			}
		}
	);

	test(
		'brings back the database and data directory with a full restore from S3',
		{ timeout: 420_000 },
		async ({ page }) => {
			const volume = dataVolume();
			const fixture = { volume, subpath: FIXTURE };
			let kept: string | undefined;
			let dropped: string | undefined;
			let snapshotId: string | undefined;
			try {
				await ensureRecoveryKey(page);
				const original = seedReadableFixture(fixture);
				kept = (await createDestinationViaApi(page, { name: `e2e-kept-${Date.now()}` })).id;

				const snapshot = await backup(page, { destination: 's3', s3DestinationId: kept });
				snapshotId = snapshot.id;
				dropped = (await createDestinationViaApi(page, { name: `e2e-dropped-${Date.now()}` })).id;
				mutate(fixture);

				const restore = await page.request.post(
					`/api/agents/0/backups/${snapshot.id}?action=restore`,
					{ data: { recoveryKey: '' }, timeout: 180_000 }
				);
				expect(restore.status(), await restore.text()).toBe(200);

				await expect
					.poll(async () => (await destinationIds(page))?.includes(dropped as string), {
						timeout: 300_000,
						intervals: [250, 500, 1000]
					})
					.toBe(false);
				expect(await destinationIds(page)).toContain(kept);
				expect(readManifest(fixture)).toEqual(ownedByArcane(original));
			} finally {
				removeFixture(volume);
				if (snapshotId) {
					await removeApiResource(page, `/api/agents/0/backups/${snapshotId}`, { data: {} });
				}
				if (kept) await deleteDestinationViaApi(page, kept);
				if (dropped) await deleteDestinationViaApi(page, dropped);
			}
		}
	);
});
