import { z } from 'zod/v4';

import type { KeyValueRow } from '#lib/components/form/key-value-editor.svelte';
import type { NetworkAttachmentRow } from '#lib/components/form/network-attachment-editor.svelte';
import type { PortMappingRow } from '#lib/components/form/port-mapping-editor.svelte';
import type { VolumeMountRow } from '#lib/components/form/volume-mount-editor.svelte';
import { m } from '#lib/paraglide/messages.js';
import type {
	ContainerEditConfig,
	ContainerEdit,
	ContainerHealthcheckCreate,
	ContainerHostConfigEdit,
	ContainerEndpointSettingsCreate,
	ContainerHostConfigCreate,
	ContainerMountCreate,
	ContainerPortBindingCreate
} from '#lib/types/container.js';
import type { ContainerCreate } from '#lib/types/ui/container.js';
import type { FormInputs } from '#lib/types/ui/form.js';
import { portText } from '#lib/utils/port-schema.js';

export const LINUX_CAPABILITIES = [
	'AUDIT_CONTROL',
	'AUDIT_READ',
	'AUDIT_WRITE',
	'BLOCK_SUSPEND',
	'BPF',
	'CHECKPOINT_RESTORE',
	'CHOWN',
	'DAC_OVERRIDE',
	'DAC_READ_SEARCH',
	'FOWNER',
	'FSETID',
	'IPC_LOCK',
	'IPC_OWNER',
	'KILL',
	'LEASE',
	'LINUX_IMMUTABLE',
	'MAC_ADMIN',
	'MAC_OVERRIDE',
	'MKNOD',
	'NET_ADMIN',
	'NET_BIND_SERVICE',
	'NET_BROADCAST',
	'NET_RAW',
	'PERFMON',
	'SETFCAP',
	'SETGID',
	'SETPCAP',
	'SETUID',
	'SYSLOG',
	'SYS_ADMIN',
	'SYS_BOOT',
	'SYS_CHROOT',
	'SYS_MODULE',
	'SYS_NICE',
	'SYS_PACCT',
	'SYS_PTRACE',
	'SYS_RAWIO',
	'SYS_RESOURCE',
	'SYS_TIME',
	'SYS_TTY_CONFIG',
	'WAKE_ALARM'
] as const;

const wholeNumber = z.int().min(0);
const HEALTH_NUMBER_FIELDS = ['healthInterval', 'healthTimeout', 'healthStartPeriod', 'healthRetries'] as const;

// A cleared number input holds null. In these fields 0 already means "no limit" or "use Docker's default".
function emptyAsZero(schema: z.ZodType<number>) {
	return schema.nullable().transform((value) => value ?? 0);
}

export const containerFormSchema = z
	.object({
		name: z
			.string()
			.trim()
			.min(1, { error: () => m.container_name_required() }),
		image: z
			.string()
			.trim()
			.min(1, { error: () => m.image_is_required() }),
		command: z.string().trim(),
		entrypoint: z.string().trim(),
		workingDir: z.string().trim(),
		user: z.string().trim(),
		hostname: z.string().trim(),
		restartPolicy: z.enum(['no', 'always', 'unless-stopped', 'on-failure']),
		// Docker reads 0 as unlimited retries, so an empty field stays undefined and is rejected below.
		restartMaxRetries: z
			.number()
			.nullable()
			.transform((value) => value ?? undefined),
		memoryMb: emptyAsZero(z.number().min(0, { error: () => m.podman_pod_invalid_number() })),
		// No lower bound: the request builders send a negative value as "no limit".
		memorySwapMb: emptyAsZero(z.number()),
		cpus: emptyAsZero(z.number().min(0, { error: () => m.podman_pod_invalid_number() })),
		cpuShares: emptyAsZero(
			z.int({ error: () => m.non_negative_integer() }).min(0, { error: () => m.non_negative_integer() })
		),
		openStdin: z.boolean(),
		tty: z.boolean(),
		privileged: z.boolean(),
		readonlyRootfs: z.boolean(),
		autoRemove: z.boolean(),
		healthMode: z.enum(['inherit', 'custom', 'disable']),
		healthTest: z.string().trim(),
		healthInterval: emptyAsZero(z.number()),
		healthTimeout: emptyAsZero(z.number()),
		healthStartPeriod: emptyAsZero(z.number()),
		healthRetries: emptyAsZero(z.number())
	})
	// These fields are only on screen for one restart policy or health mode, so a hidden value can't block saving.
	.superRefine((values, ctx) => {
		const visibleFields = [
			...(values.restartPolicy === 'on-failure' ? (['restartMaxRetries'] as const) : []),
			...(values.healthMode === 'custom' ? HEALTH_NUMBER_FIELDS : [])
		];
		for (const field of visibleFields) {
			if (wholeNumber.safeParse(values[field]).success) continue;
			ctx.addIssue({ code: 'custom', path: [field], message: m.non_negative_integer() });
		}
	});

export type ContainerFormSchema = typeof containerFormSchema;
export type ContainerFormValues = z.infer<ContainerFormSchema>;

export type ContainerFormRows = {
	env: KeyValueRow[];
	labels: KeyValueRow[];
	ports: PortMappingRow[];
	volumes: VolumeMountRow[];
	networks: NetworkAttachmentRow[];
	capAdd: string[];
	capDrop: string[];
};

const rowText = z.string().trim();
const incompleteRow = { error: () => m.incomplete_rows() };
const keyValueRow = z.object({ key: rowText, value: rowText }).refine((row) => row.key || !row.value, incompleteRow);

// Docker also takes a host port range such as 8000-8010 and publishes on a free port from it.
function isHostPort(value: string): boolean {
	const [first = '', last, ...rest] = value.split('-');
	if (last === undefined) return portText(0).safeParse(value).success;
	const isPort = (port: string) => port !== '' && portText(1).safeParse(port).success;
	return rest.length === 0 && isPort(first) && isPort(last) && Number(first) <= Number(last);
}

const containerRowsSchema = z.object({
	env: z.array(keyValueRow),
	labels: z.array(keyValueRow),
	ports: z.array(
		z
			.object({
				hostIp: rowText.pipe(z.union([z.literal(''), z.ipv4(), z.ipv6()], { error: () => m.invalid_ip_address() })),
				hostPort: rowText.refine(isHostPort, { error: () => m.whole_number_range({ min: 0, max: 65535 }) }),
				containerPort: portText(1)
			})
			.refine((row) => row.containerPort || !(row.hostIp || row.hostPort), incompleteRow)
	),
	volumes: z.array(
		z.object({ kind: z.enum(['bind', 'volume', 'mount']), source: rowText, target: rowText }).refine((row) => {
			// Mount rows only come from Docker, and their paths can't be edited here.
			if (row.kind === 'mount') return true;
			if (!row.target) return !row.source;
			// A volume without a source is an anonymous volume.
			return row.source || row.kind === 'volume';
		}, incompleteRow)
	),
	networks: z.array(
		z
			.object({
				network: rowText,
				aliases: rowText,
				ipv4Address: rowText.pipe(z.union([z.literal(''), z.ipv4({ error: () => m.invalid_ipv4_address() })]))
			})
			.refine((row) => row.network || !(row.aliases || row.ipv4Address), incompleteRow)
	)
});

export type ContainerRowErrors = Partial<Record<keyof z.infer<typeof containerRowsSchema>, string[]>>;

// Rows still as they were loaded are skipped, so a container Docker already runs can always be saved.
export function containerRowErrors(rows: ContainerFormRows, loaded: ContainerFormRows): ContainerRowErrors {
	function edited<T>(current: T[], original: T[]): T[] {
		const known = new Set(original.map((row) => JSON.stringify(row)));
		return current.filter((row) => !known.has(JSON.stringify(row)));
	}

	const { error } = containerRowsSchema.safeParse({
		env: edited(rows.env, loaded.env),
		labels: edited(rows.labels, loaded.labels),
		ports: edited(rows.ports, loaded.ports),
		volumes: edited(rows.volumes, loaded.volumes),
		networks: edited(rows.networks, loaded.networks)
	});
	return error ? z.flattenError(error).fieldErrors : {};
}

function splitShellWords(input: string): string[] {
	const words: string[] = [];
	const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
	for (const match of input.matchAll(re)) {
		words.push(match[1] ?? match[2] ?? match[3] ?? '');
	}
	return words;
}

function joinShellWords(words: string[] | undefined): string {
	if (!words?.length) return '';
	return words.map((word) => (/\s/.test(word) ? `"${word}"` : word)).join(' ');
}

export function emptyContainerFormValues(): ContainerFormValues {
	return {
		name: '',
		image: '',
		command: '',
		entrypoint: '',
		workingDir: '',
		user: '',
		hostname: '',
		restartPolicy: 'no',
		restartMaxRetries: 0,
		memoryMb: 0,
		memorySwapMb: 0,
		cpus: 0,
		cpuShares: 0,
		openStdin: false,
		tty: false,
		privileged: false,
		readonlyRootfs: false,
		autoRemove: false,
		healthMode: 'inherit',
		healthTest: '',
		healthInterval: 0,
		healthTimeout: 0,
		healthStartPeriod: 0,
		healthRetries: 0
	};
}

export function emptyContainerFormRows(): ContainerFormRows {
	return { env: [], labels: [], ports: [], volumes: [], networks: [], capAdd: [], capDrop: [] };
}

function healthModeFromConfig(hc: ContainerHealthcheckCreate | undefined): ContainerFormValues['healthMode'] {
	if (!hc || !hc.test?.length) return 'inherit';
	if (hc.test[0] === 'NONE') return 'disable';
	return 'custom';
}

function healthTestToString(test: string[] | undefined): string {
	if (!test?.length) return '';
	if (test[0] === 'CMD-SHELL') return test.slice(1).join(' ');
	if (test[0] === 'CMD') return joinShellWords(test.slice(1));
	return joinShellWords(test);
}

export function formValuesFromEditConfig(cfg: ContainerEditConfig): ContainerFormValues {
	const hc = cfg.hostConfig;
	return {
		...emptyContainerFormValues(),
		name: cfg.name,
		image: cfg.image,
		command: joinShellWords(cfg.command),
		entrypoint: joinShellWords(cfg.entrypoint),
		workingDir: cfg.workingDir ?? '',
		user: cfg.user ?? '',
		hostname: cfg.hostname ?? '',
		restartPolicy: hc.restartPolicy?.name || 'no',
		restartMaxRetries: hc.restartPolicy?.maximumRetryCount ?? 0,
		memoryMb: hc.memory ? Math.round(hc.memory / (1024 * 1024)) : 0,
		memorySwapMb: hc.memorySwap && hc.memorySwap > 0 ? Math.round(hc.memorySwap / (1024 * 1024)) : 0,
		cpus: hc.nanoCpus ? hc.nanoCpus / 1e9 : 0,
		cpuShares: hc.cpuShares ?? 0,
		privileged: !!hc.privileged,
		readonlyRootfs: !!hc.readonlyRootfs,
		autoRemove: !!hc.autoRemove,
		healthMode: healthModeFromConfig(cfg.healthcheck),
		healthTest: cfg.healthcheck?.test?.[0] === 'NONE' ? '' : healthTestToString(cfg.healthcheck?.test),
		healthInterval: cfg.healthcheck?.interval ?? 0,
		healthTimeout: cfg.healthcheck?.timeout ?? 0,
		healthStartPeriod: cfg.healthcheck?.startPeriod ?? 0,
		healthRetries: cfg.healthcheck?.retries ?? 0
	};
}

export function parseBindString(bind: string): VolumeMountRow {
	const parts = bind.split(':');
	// A lone path is where an anonymous volume is mounted.
	if (parts.length === 1) return { kind: 'volume', source: '', target: bind, readOnly: false };
	const source = parts[0] ?? '';
	const target = parts[1] ?? '';
	const optionTokens = (parts[2] ?? '').split(',').filter(Boolean);
	const readOnly = optionTokens.includes('ro');
	const rawOptions = optionTokens.filter((token) => token !== 'ro' && token !== 'rw').join(',');
	const kind = source.startsWith('/') || source.startsWith('.') || source.startsWith('~') ? 'bind' : 'volume';
	return { kind, source, target, readOnly, rawOptions: rawOptions || undefined };
}

function serializeBindRow(row: VolumeMountRow): string {
	const options = row.rawOptions ? row.rawOptions.split(',').filter(Boolean) : [];
	if (row.readOnly) options.push('ro');
	const suffix = options.length > 0 ? `:${options.join(',')}` : '';
	return `${row.source.trim()}:${row.target.trim()}${suffix}`;
}

function portRowsFromEditConfig(cfg: ContainerEditConfig): PortMappingRow[] {
	const ports: PortMappingRow[] = [];
	for (const [portSpec, bindings] of Object.entries(cfg.hostConfig.portBindings ?? {})) {
		const [portPart, protocolPart] = portSpec.split('/');
		for (const binding of bindings) {
			ports.push({
				hostIp: binding.hostIp ?? '',
				hostPort: binding.hostPort ?? '',
				containerPort: portPart ?? '',
				protocol: protocolPart === 'udp' ? 'udp' : 'tcp'
			});
		}
	}

	return ports;
}

function volumeRowsFromEditConfig(cfg: ContainerEditConfig): VolumeMountRow[] {
	const volumes: VolumeMountRow[] = [];

	for (const bind of cfg.hostConfig.binds ?? []) {
		volumes.push(parseBindString(bind));
	}
	for (const mount of cfg.hostConfig.mounts ?? []) {
		volumes.push({
			kind: 'mount',
			mountType: mount.type,
			source: mount.source,
			target: mount.target,
			readOnly: !!mount.readOnly
		});
	}

	return volumes;
}

export function rowsFromEditConfig(cfg: ContainerEditConfig): ContainerFormRows {
	const rows = emptyContainerFormRows();

	for (const entry of cfg.environment ?? []) {
		const eq = entry.indexOf('=');
		rows.env.push(eq === -1 ? { key: entry, value: '' } : { key: entry.slice(0, eq), value: entry.slice(eq + 1) });
	}

	for (const [key, value] of Object.entries(cfg.labels ?? {})) {
		rows.labels.push({ key, value });
	}

	rows.ports = portRowsFromEditConfig(cfg);
	rows.volumes = volumeRowsFromEditConfig(cfg);

	for (const [network, endpoint] of Object.entries(cfg.networks ?? {})) {
		rows.networks.push({
			network,
			aliases: (endpoint.aliases ?? []).join(', '),
			ipv4Address: endpoint.ipv4Address ?? ''
		});
	}

	rows.capAdd = [...(cfg.hostConfig.capAdd ?? [])];
	rows.capDrop = [...(cfg.hostConfig.capDrop ?? [])];

	return rows;
}

function buildHealthcheck(
	values: ContainerFormValues,
	current?: ContainerHealthcheckCreate
): ContainerHealthcheckCreate | undefined {
	if (values.healthMode === 'disable') return { test: ['NONE'] };
	if (values.healthMode !== 'custom' || !values.healthTest.trim()) return undefined;
	const testUnchanged = values.healthTest.trim() === healthTestToString(current?.test).trim();
	return {
		test: testUnchanged ? current?.test : ['CMD-SHELL', values.healthTest.trim()],
		interval: values.healthInterval || undefined,
		timeout: values.healthTimeout || undefined,
		startPeriod: values.healthStartPeriod || undefined,
		startInterval: current?.startInterval,
		retries: values.healthRetries || undefined
	};
}

export function buildEnv(rows: ContainerFormRows): string[] {
	return rows.env.filter((row) => row.key.trim()).map((row) => `${row.key.trim()}=${row.value}`);
}

function buildLabels(rows: ContainerFormRows): Record<string, string> {
	const labels: Record<string, string> = {};
	for (const row of rows.labels) {
		if (row.key.trim()) labels[row.key.trim()] = row.value;
	}
	return labels;
}

function buildPortBindings(rows: ContainerFormRows): Record<string, ContainerPortBindingCreate[]> {
	const bindings: Record<string, ContainerPortBindingCreate[]> = {};
	for (const row of rows.ports) {
		if (!row.containerPort.trim()) continue;
		const key = `${row.containerPort.trim()}/${row.protocol}`;
		const binding: ContainerPortBindingCreate = { hostPort: row.hostPort.trim() };
		if (row.hostIp.trim()) binding.hostIp = row.hostIp.trim();
		bindings[key] = [...(bindings[key] ?? []), binding];
	}
	return bindings;
}

export function buildBinds(rows: ContainerFormRows): string[] {
	return rows.volumes
		.filter((row) => row.kind !== 'mount' && row.source.trim() && row.target.trim())
		.map(serializeBindRow);
}

function buildMounts(rows: ContainerFormRows): ContainerMountCreate[] {
	const mounts = rows.volumes
		.filter((row) => row.kind === 'mount')
		.map((row) => ({
			type: row.mountType ?? 'volume',
			source: row.source,
			target: row.target,
			readOnly: row.readOnly
		}));
	// A volume without a source is an anonymous volume. Docker Desktop refuses those as binds.
	const anonymousVolumes = rows.volumes
		.filter((row) => row.kind === 'volume' && !row.source.trim() && row.target.trim())
		.map((row) => ({ type: 'volume', source: '', target: row.target.trim(), readOnly: row.readOnly }));
	return [...mounts, ...anonymousVolumes];
}

function buildEndpoints(rows: ContainerFormRows): Record<string, ContainerEndpointSettingsCreate> {
	const endpoints: Record<string, ContainerEndpointSettingsCreate> = {};
	for (const row of rows.networks) {
		if (!row.network.trim()) continue;
		const endpoint: ContainerEndpointSettingsCreate = {};
		const aliases = row.aliases
			.split(',')
			.map((alias) => alias.trim())
			.filter(Boolean);
		if (aliases.length > 0) endpoint.aliases = aliases;
		if (row.ipv4Address.trim()) endpoint.ipv4Address = row.ipv4Address.trim();
		endpoints[row.network.trim()] = endpoint;
	}
	return endpoints;
}

function buildRestartPolicy(values: ContainerFormValues) {
	return {
		name: values.restartPolicy,
		maximumRetryCount: values.restartPolicy === 'on-failure' ? values.restartMaxRetries : undefined
	};
}

export function toCreateRequest(values: ContainerFormValues, rows: ContainerFormRows): ContainerCreate {
	const env = buildEnv(rows);
	const labels = buildLabels(rows);
	const portBindings = buildPortBindings(rows);
	const binds = buildBinds(rows);
	const mounts = buildMounts(rows);
	const endpoints = buildEndpoints(rows);

	const hostConfig: ContainerHostConfigCreate = {
		binds: binds.length > 0 ? binds : undefined,
		mounts: mounts.length > 0 ? mounts : undefined,
		portBindings: Object.keys(portBindings).length > 0 ? portBindings : undefined,
		restartPolicy: values.restartPolicy !== 'no' ? buildRestartPolicy(values) : undefined,
		privileged: values.privileged || undefined,
		readonlyRootfs: values.readonlyRootfs || undefined,
		autoRemove: values.autoRemove || undefined,
		memory: values.memoryMb > 0 ? Math.round(values.memoryMb * 1024 * 1024) : undefined,
		memorySwap: values.memorySwapMb > 0 ? Math.round(values.memorySwapMb * 1024 * 1024) : undefined,
		nanoCpus: values.cpus > 0 ? Math.round(values.cpus * 1e9) : undefined,
		cpuShares: values.cpuShares > 0 ? values.cpuShares : undefined,
		capAdd: rows.capAdd.length > 0 ? [...rows.capAdd] : undefined,
		capDrop: rows.capDrop.length > 0 ? [...rows.capDrop] : undefined
	};

	return {
		name: values.name,
		image: values.image,
		cmd: values.command ? splitShellWords(values.command) : undefined,
		openStdin: values.openStdin,
		tty: values.tty,
		entrypoint: values.entrypoint ? splitShellWords(values.entrypoint) : undefined,
		workingDir: values.workingDir || undefined,
		user: values.user || undefined,
		hostname: values.hostname || undefined,
		env: env.length > 0 ? env : undefined,
		labels: Object.keys(labels).length > 0 ? labels : undefined,
		healthcheck: buildHealthcheck(values),
		hostConfig,
		networkingConfig: Object.keys(endpoints).length > 0 ? { endpointsConfig: endpoints } : undefined
	};
}

// The edit request carries every form-owned section (empty included), except an unchanged
// healthcheck or memory limit; the backend preserves anything it does not receive.
export function toEditRequest(
	values: ContainerFormValues,
	rows: ContainerFormRows,
	current: ContainerEditConfig
): ContainerEdit {
	const initial = formValuesFromEditConfig(current);
	const healthcheck = buildHealthcheck(values, current.healthcheck);
	const healthcheckUnchanged =
		JSON.stringify(healthcheck) === JSON.stringify(buildHealthcheck(initial, current.healthcheck));
	const hostConfig: ContainerHostConfigEdit = {
		binds: buildBinds(rows),
		mounts: buildMounts(rows),
		portBindings: buildPortBindings(rows),
		restartPolicy: buildRestartPolicy(values),
		privileged: values.privileged,
		readonlyRootfs: values.readonlyRootfs,
		autoRemove: values.autoRemove,
		memory: values.memoryMb === initial.memoryMb ? undefined : Math.round(values.memoryMb * 1024 * 1024),
		memorySwap:
			values.memorySwapMb === initial.memorySwapMb
				? undefined
				: Math.round(Math.max(values.memorySwapMb, 0) * 1024 * 1024),
		nanoCpus: Math.round(values.cpus * 1e9),
		cpuShares: values.cpuShares,
		capAdd: [...rows.capAdd],
		capDrop: [...rows.capDrop]
	};

	return {
		name: values.name,
		image: values.image,
		workingDir: values.workingDir,
		user: values.user,
		hostname: values.hostname,
		command: values.command === initial.command.trim() ? (current.command ?? []) : splitShellWords(values.command),
		entrypoint:
			values.entrypoint === initial.entrypoint.trim() ? (current.entrypoint ?? []) : splitShellWords(values.entrypoint),
		environment: buildEnv(rows),
		labels: buildLabels(rows),
		healthcheck: healthcheckUnchanged ? undefined : healthcheck,
		clearHealthcheck: values.healthMode === 'inherit' && initial.healthMode !== 'inherit',
		hostConfig,
		networkingConfig: { endpointsConfig: buildEndpoints(rows) }
	};
}

export function hasContainerFormChanges(
	inputs: FormInputs<ContainerFormValues>,
	initialValues: ContainerFormValues,
	rows: ContainerFormRows,
	initialRowsSnapshot: string
): boolean {
	for (const key of Object.keys(initialValues) as (keyof ContainerFormValues)[]) {
		if (JSON.stringify(inputs[key].value) !== JSON.stringify(initialValues[key])) return true;
	}
	return JSON.stringify(rows) !== initialRowsSnapshot;
}
