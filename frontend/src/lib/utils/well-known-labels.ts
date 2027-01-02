import type { UserPreferences } from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';

export type LabelEntry = {
	key: string;
	value: string;
};

export type LabelValue =
	| { kind: 'text'; text: string }
	| { kind: 'code'; code: string }
	| { kind: 'boolean'; value: boolean }
	| { kind: 'url'; href: string; display: string }
	| { kind: 'urls'; items: Array<{ href: string; display: string }> }
	| { kind: 'datetime'; iso: string }
	| { kind: 'icon'; rawValue: string; previewUrl: string | null }
	| { kind: 'hours'; hours: number };

export type LabelField = {
	label: string;
	rawKey: string;
	value: LabelValue;
};

export type LabelResourceKind = 'router' | 'service' | 'middleware' | 'job';

export type LabelResource = {
	id: string;
	kind: LabelResourceKind;
	name: string;
	meta: string[];
	codeBlock?: {
		kind: 'rule' | 'command';
		value: string;
		rawKey: string;
		links?: Array<{
			label: string;
			href: string | null;
			port?: string;
			containerPort?: string;
			service?: string;
		}>;
	};
	fields: LabelField[];
};

export type LabelGroupId = 'traefik' | 'caddy' | 'pangolin' | 'arcane' | 'oci' | 'ofelia' | 'watchtower' | 'compose';

export type LabelGroup = {
	id: LabelGroupId;
	fields: LabelField[];
	resources: LabelResource[];
};

export type ParsedLabelsResult = {
	groups: LabelGroup[];
	other: LabelEntry[];
};

const STRICT_BOOL_TRUE = new Set(['true']);
const STRICT_BOOL_FALSE = new Set(['false']);
const LOOSE_BOOL_TRUE = new Set(['true', '1', 'yes', 'on']);
const LOOSE_BOOL_FALSE = new Set(['false', '0', 'no', 'off']);
const BOOL_KEYS = new Set([
	'enable',
	'enabled',
	'updater',
	'update-check',
	'oneoff',
	'tls',
	'no-overlap',
	'passhostheader',
	'monitor-only',
	'no-pull',
	'hidden',
	'agent',
	'server',
	'upgrader',
	'recovery',
	'internal.resource',
	'volume-helper',
	'created'
]);
const LIST_KEYS = new Set([
	'depends-on',
	'depends_on',
	'entrypoints',
	'middlewares',
	'config_files',
	'environment_file'
]);
const TEXT_KEYS = new Set(['title', 'description', 'authors', 'vendor']);
const ICON_VARIANTS: Record<string, '' | 'light' | 'dark'> = {
	'com.getarcaneapp.arcane.icon': '',
	'arcane.icon': '',
	'com.getarcaneapp.arcane.icon-light': 'light',
	'arcane.icon-light': 'light',
	'com.getarcaneapp.arcane.icon-dark': 'dark',
	'arcane.icon-dark': 'dark'
};

const ISO_DATETIME_REGEX = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/;
const TRAEFIK_RESOURCE_REGEX = /^traefik\.(http|tcp|udp)\.(routers|services|middlewares)\.([^.]+)(?:\.(.+))?$/i;
const TRAEFIK_HOST_CLAUSE_REGEX = /\b(Host|HostSNI)\(([^)]+)\)/g;
const TRAEFIK_QUOTED_ARG_REGEX = /[`'"]([^`'"]+)[`'"]/g;
const HOSTNAME_REGEX = /^(?:localhost|(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,})$/;
const CADDY_KEY_RE = /^(caddy(?:_\d+)?)(?:\.(.*))?$/i;
const PANGOLIN_RESOURCE_REGEX =
	/^pangolin\.(public-resources|private-resources|proxy-resources|client-resources)\.([^.]+)\.(.+)$/i;
const PANGOLIN_PREFIX_TYPES: Record<string, 'public' | 'private'> = {
	'public-resources': 'public',
	'proxy-resources': 'public',
	'private-resources': 'private',
	'client-resources': 'private'
};
const OFELIA_JOB_REGEX = /^ofelia\.(job-exec|job-run|job-local|job-service-run)\.(.+)\.([^.]+)$/i;

type StructuredRule = {
	id: Exclude<LabelGroupId, 'traefik' | 'caddy' | 'pangolin' | 'ofelia'>;
	matches: (lowerKey: string) => boolean;
	prefixes: string[];
};

const STRUCTURED_RULES: StructuredRule[] = [
	{
		id: 'arcane',
		matches: (k) =>
			k.startsWith('com.getarcaneapp.') ||
			k.startsWith('app.getarcane.') ||
			k.startsWith('io.getarcane.') ||
			k === 'com.arcane.created' ||
			Object.hasOwn(ICON_VARIANTS, k),
		prefixes: [
			'com.getarcaneapp.arcane.',
			'com.getarcaneapp.',
			'app.getarcane.',
			'io.getarcane.',
			'arcane.',
			'com.arcane.'
		]
	},
	{
		id: 'oci',
		matches: (k) => k.startsWith('org.opencontainers.'),
		prefixes: ['org.opencontainers.image.', 'org.opencontainers.']
	},
	{
		id: 'watchtower',
		matches: (k) => k.startsWith('com.centurylinklabs.watchtower.'),
		prefixes: ['com.centurylinklabs.watchtower.']
	},
	{
		id: 'compose',
		matches: (k) => k.startsWith('com.docker.compose.'),
		prefixes: ['com.docker.compose.']
	}
];

function parseBool(raw: string, loose: boolean): boolean | null {
	const value = raw.trim().toLowerCase();
	if ((loose ? LOOSE_BOOL_TRUE : STRICT_BOOL_TRUE).has(value)) return true;
	if ((loose ? LOOSE_BOOL_FALSE : STRICT_BOOL_FALSE).has(value)) return false;
	return null;
}

function splitCsv(raw: string): string[] {
	return raw
		.split(',')
		.map((item) => item.trim())
		.filter(Boolean);
}

export function toSafeHttpUrl(raw: string): string | null {
	const trimmed = raw.trim();
	if (!trimmed || /\s/.test(trimmed)) return null;
	try {
		const url = new URL(trimmed);
		return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
	} catch {
		return null;
	}
}

export function resolveIconPreviewUrl(
	raw: string,
	variant: '' | 'light' | 'dark',
	catalog: NonNullable<UserPreferences['iconCatalog']>
): string | null {
	const trimmed = raw.trim();
	if (!trimmed || trimmed.toLowerCase().startsWith('data:')) return null;
	const direct = toSafeHttpUrl(trimmed);
	if (direct) return direct;
	const slug = encodeURIComponent(trimmed);
	if (catalog === 'dashboard-icons') {
		return `https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg/${slug}.svg`;
	}
	return `https://cdn.jsdelivr.net/gh/selfhst/icons@main/svg/${slug}${variant ? `-${variant}` : ''}.svg`;
}

const KNOWN_FIELD_LABELS: Record<string, () => string> = {
	title: m.title,
	description: m.common_description,
	version: m.common_version,
	revision: m.revision,
	created: m.common_created,
	authors: m.authors,
	vendor: m.vendor,
	licenses: m.licenses,
	source: m.source,
	url: m.url,
	documentation: m.common_documentation,
	'ref.name': m.reference_name,
	'base.name': m.base_image,
	'base.digest': m.base_digest,
	icon: m.icon,
	'icon-light': m.light_icon,
	'icon-dark': m.dark_icon,
	updater: m.auto_update_title,
	'update-check': m.update_checks,
	'updater.strategy': m.editor_compose_updater_strategy_detail,
	'updater.constraint': m.editor_compose_updater_constraint_detail,
	'updater.tag-pattern': m.editor_compose_updater_tag_pattern_detail,
	'updater.delay': m.update_delay,
	'updater.configured-image': m.configured_image,
	'depends-on': m.depends_on,
	depends_on: m.depends_on,
	'stop-signal': m.stop_signal,
	agent: m.agent,
	hidden: m.hidden,
	'internal.resource': m.internal,
	enable: m.common_enabled,
	enabled: m.common_enabled,
	'docker.network': m.resource_network_cap,
	entrypoints: m.entrypoints,
	service: m.swarm_service,
	middlewares: m.middlewares,
	priority: m.priority,
	tls: m.tls,
	'tls.certresolver': m.cert_resolver,
	'loadbalancer.server.scheme': m.scheme,
	'loadbalancer.server.url': m.url,
	'loadbalancer.passhostheader': m.pass_host_header,
	schedule: m.jobs_schedule,
	command: m.common_command,
	container: m.container,
	image: m.common_image,
	user: m.common_user,
	'no-overlap': m.no_overlap,
	'monitor-only': m.monitor_only,
	'no-pull': m.no_pull,
	scope: m.common_scope,
	project: m.project,
	'project.working_dir': m.common_working_directory,
	'project.config_files': m.config_files,
	'project.environment_file': m.environment_file,
	'container-number': m.container_number,
	oneoff: m.one_off,
	'config-hash': m.config_hash,
	// Caddy
	encode: m.caddy_compression,
	'tls.dns': m.caddy_tls_dns,
	header_up: m.caddy_request_header,
	// Pangolin
	'full-domain': m.pangolin_domain,
	protocol: m.pangolin_protocol,
	'proxy-port': m.pangolin_proxy_port,
	port: m.pangolin_port
};

function resolveFieldLabel(suffix: string, rawKey: string): string {
	const key = suffix.toLowerCase();
	if (Object.hasOwn(KNOWN_FIELD_LABELS, key)) return KNOWN_FIELD_LABELS[key]!();
	let lastSegment = key.split('.').at(-1) ?? key;
	lastSegment = lastSegment.replace(/_\d+$/, '');
	if (Object.hasOwn(KNOWN_FIELD_LABELS, lastSegment)) return KNOWN_FIELD_LABELS[lastSegment]!();
	return suffix || rawKey;
}

function formatFieldValue(
	rawKey: string,
	suffix: string,
	rawValue: string,
	iconCatalog: NonNullable<UserPreferences['iconCatalog']>
): LabelValue {
	const lowerKey = rawKey.toLowerCase();
	const lowerSuffix = suffix.toLowerCase();
	const lastSegment = lowerSuffix.split('.').at(-1) ?? lowerSuffix;

	if (Object.hasOwn(ICON_VARIANTS, lowerKey)) {
		return {
			kind: 'icon',
			rawValue,
			previewUrl: resolveIconPreviewUrl(rawValue, ICON_VARIANTS[lowerKey]!, iconCatalog)
		};
	}
	if (lowerKey === 'com.getarcaneapp.arcane.updater.delay' && /^\d+$/.test(rawValue.trim())) {
		return { kind: 'hours', hours: Number.parseInt(rawValue.trim(), 10) };
	}

	const boolVal = parseBool(
		rawValue,
		BOOL_KEYS.has(lowerSuffix) || BOOL_KEYS.has(lastSegment) || lowerKey === 'com.getarcaneapp.arcane'
	);
	if (boolVal !== null) return { kind: 'boolean', value: boolVal };

	const href = toSafeHttpUrl(rawValue);
	if (href) return { kind: 'url', href, display: rawValue.trim() };

	if (ISO_DATETIME_REGEX.test(rawValue.trim()) && !Number.isNaN(Date.parse(rawValue.trim()))) {
		return { kind: 'datetime', iso: rawValue.trim() };
	}

	if (LIST_KEYS.has(lastSegment)) {
		const items = splitCsv(rawValue).map((item) => {
			if (lowerKey !== 'com.docker.compose.depends_on') return item;
			const [svc, cond] = item.split(':');
			return svc && cond ? `${svc} (${cond})` : item;
		});
		if (items.length > 0) return { kind: 'code', code: items.join(', ') };
	}

	if (TEXT_KEYS.has(lastSegment)) {
		return { kind: 'text', text: rawValue };
	}

	return { kind: 'code', code: rawValue };
}

function stripPrefix(key: string, prefixes: string[]): string {
	const lower = key.toLowerCase();
	const matched = prefixes.find((prefix) => lower.startsWith(prefix));
	return matched ? key.slice(matched.length) : key;
}

function parseStructuredGroup(
	rule: StructuredRule,
	entries: LabelEntry[],
	iconCatalog: NonNullable<UserPreferences['iconCatalog']>
): LabelGroup {
	const fields: LabelField[] = entries.map((entry) => {
		const suffix = stripPrefix(entry.key, rule.prefixes);
		return {
			label: resolveFieldLabel(suffix, entry.key),
			rawKey: entry.key,
			value: formatFieldValue(entry.key, suffix, entry.value, iconCatalog)
		};
	});
	return { id: rule.id, fields, resources: [] };
}

function extractTraefikHosts(
	rule: string,
	protocol: string,
	useHttps: boolean,
	serverPort?: string | null
): Array<{ label: string; href: string | null; containerPort?: string }> {
	const seen = new Set<string>();
	const links: Array<{
		label: string;
		href: string | null;
		containerPort?: string;
	}> = [];
	for (const match of rule.matchAll(TRAEFIK_HOST_CLAUSE_REGEX)) {
		for (const arg of (match[2] ?? '').matchAll(TRAEFIK_QUOTED_ARG_REGEX)) {
			const host = (arg[1] ?? '').trim();
			if (!host || !HOSTNAME_REGEX.test(host) || seen.has(host.toLowerCase())) continue;
			seen.add(host.toLowerCase());
			if (protocol === 'http' && match[1] === 'Host') {
				const href = `${useHttps ? 'https' : 'http'}://${host}`;
				links.push({
					label: href,
					href,
					...(serverPort ? { containerPort: serverPort } : {})
				});
			} else {
				links.push({ label: host, href: null });
			}
		}
	}
	return links;
}

const TRAEFIK_KIND_TO_SINGULAR: Record<'routers' | 'services' | 'middlewares', LabelResourceKind> = {
	routers: 'router',
	services: 'service',
	middlewares: 'middleware'
};

function parseTraefikGroup(
	entries: LabelEntry[],
	iconCatalog: NonNullable<UserPreferences['iconCatalog']>
): LabelGroup {
	const fields: LabelField[] = [];
	const buckets: Record<
		'routers' | 'services' | 'middlewares',
		Map<
			string,
			{
				protocol: string;
				name: string;
				props: Array<{ prop: string; entry: LabelEntry }>;
			}
		>
	> = {
		routers: new Map(),
		services: new Map(),
		middlewares: new Map()
	};

	for (const entry of entries) {
		const match = TRAEFIK_RESOURCE_REGEX.exec(entry.key);
		if (!match) {
			const suffix = entry.key.slice('traefik.'.length);
			fields.push({
				label: resolveFieldLabel(suffix, entry.key),
				rawKey: entry.key,
				value: formatFieldValue(entry.key, suffix, entry.value, iconCatalog)
			});
			continue;
		}
		const protocol = (match[1] ?? 'http').toLowerCase();
		const kind = (match[2] ?? 'routers').toLowerCase() as 'routers' | 'services' | 'middlewares';
		const name = match[3] ?? '';
		const id = `${protocol}:${name}`;
		let item = buckets[kind].get(id);
		if (!item) {
			item = { protocol, name, props: [] };
			buckets[kind].set(id, item);
		}
		item.props.push({ prop: match[4] ?? '', entry });
	}

	// Resolve the port each service exposes so router links can be matched to
	// published container ports. A service may declare a port directly or via a
	// loadbalancer.server.url.
	const servicePorts = new Map<string, string | null>();
	for (const { protocol, name, props } of buckets.services.values()) {
		let port: string | null = null;
		let url: string | null = null;
		for (const { prop, entry } of props) {
			const lower = prop.toLowerCase();
			if (lower === 'loadbalancer.server.port') port = entry.value;
			else if (lower === 'loadbalancer.server.url') url = entry.value;
		}
		if (!port && url) {
			const parsed = toSafeHttpUrl(url);
			port = parsed ? new URL(parsed).port || null : null;
		}
		servicePorts.set(`${protocol}:${name}`, port);
	}

	const buildResources = (kind: 'routers' | 'services' | 'middlewares'): LabelResource[] =>
		Array.from(buckets[kind].values())
			.sort((a, b) => a.protocol.localeCompare(b.protocol) || a.name.localeCompare(b.name))
			.map(({ protocol, name, props }) => {
				const meta: string[] = [protocol.toUpperCase()];
				const resourceFields: LabelField[] = [];
				let codeBlock: LabelResource['codeBlock'];
				let tlsEnabled: boolean | undefined;
				let tlsRawKey: string | undefined;
				let certResolver: string | undefined;
				let certResolverRawKey: string | undefined;
				let hasSecureEntrypoint = false;
				const mwTypes = new Set<string>();
				let linkedService: string | undefined;

				for (const { prop, entry } of props) {
					const lowerProp = prop.toLowerCase();
					if (kind === 'routers' && lowerProp === 'service') {
						linkedService = entry.value;
					}
					if (kind === 'routers' && lowerProp === 'rule') {
						codeBlock = { kind: 'rule', value: entry.value, rawKey: entry.key };
						continue;
					}
					if (kind === 'routers' && lowerProp === 'tls') {
						const parsedTls = parseBool(entry.value, true);
						if (parsedTls !== null) {
							tlsEnabled = parsedTls;
							tlsRawKey = entry.key;
							continue;
						}
					}
					if (kind === 'routers' && lowerProp === 'tls.certresolver') {
						certResolver = entry.value;
						certResolverRawKey = entry.key;
						if (tlsEnabled === undefined) tlsEnabled = true;
						continue;
					}
					if (kind === 'routers' && lowerProp === 'entrypoints') {
						const eps = splitCsv(entry.value);
						hasSecureEntrypoint = eps.some((ep) => /^(?:https|.*secure)$/i.test(ep));
					}
					if (kind === 'services' && lowerProp === 'loadbalancer.server.port') {
						meta.push(m.port_number({ port: entry.value }));
						continue;
					}
					if (kind === 'middlewares') {
						const dot = prop.indexOf('.');
						const mwType = dot === -1 ? prop : prop.slice(0, dot);
						const nested = dot === -1 ? prop : prop.slice(dot + 1);
						if (mwType) mwTypes.add(mwType);
						resourceFields.push({
							label: nested || mwType || entry.key,
							rawKey: entry.key,
							value: formatFieldValue(entry.key, nested, entry.value, iconCatalog)
						});
						continue;
					}
					resourceFields.push({
						label: resolveFieldLabel(prop, entry.key),
						rawKey: entry.key,
						value: formatFieldValue(entry.key, prop, entry.value, iconCatalog)
					});
				}

				if (tlsEnabled === true) {
					meta.push(certResolver ? `${m.tls()} (${certResolver})` : m.tls());
				} else if (tlsEnabled === false) {
					resourceFields.push({
						label: m.tls(),
						rawKey: tlsRawKey ?? '',
						value: { kind: 'boolean', value: false }
					});
					if (certResolver && certResolverRawKey) {
						resourceFields.push({
							label: m.cert_resolver(),
							rawKey: certResolverRawKey,
							value: { kind: 'code', code: certResolver }
						});
					}
				}
				for (const mwType of mwTypes) {
					meta.push(mwType);
				}
				const serverPort =
					kind === 'routers' && linkedService ? servicePorts.get(`${protocol}:${linkedService}`) : undefined;
				if (codeBlock) {
					codeBlock.links = extractTraefikHosts(
						codeBlock.value,
						protocol,
						Boolean(tlsEnabled || hasSecureEntrypoint),
						serverPort
					);
				}

				return {
					id: `${kind}:${protocol}:${name}`,
					kind: TRAEFIK_KIND_TO_SINGULAR[kind],
					name,
					meta,
					codeBlock,
					fields: resourceFields
				};
			});

	const resources: LabelResource[] = [
		...buildResources('routers'),
		...buildResources('services'),
		...buildResources('middlewares')
	];

	return { id: 'traefik', fields, resources };
}

function parseOfeliaGroup(entries: LabelEntry[], iconCatalog: NonNullable<UserPreferences['iconCatalog']>): LabelGroup {
	const fields: LabelField[] = [];
	const jobMap = new Map<
		string,
		{
			type: string;
			name: string;
			props: Array<{ prop: string; entry: LabelEntry }>;
		}
	>();

	for (const entry of entries) {
		const match = OFELIA_JOB_REGEX.exec(entry.key);
		if (!match) {
			const suffix = entry.key.slice('ofelia.'.length);
			fields.push({
				label: resolveFieldLabel(suffix, entry.key),
				rawKey: entry.key,
				value: formatFieldValue(entry.key, suffix, entry.value, iconCatalog)
			});
			continue;
		}
		const type = (match[1] ?? 'job-exec').toLowerCase();
		const name = match[2] ?? '';
		const id = `${type}:${name}`;
		let job = jobMap.get(id);
		if (!job) {
			job = { type, name, props: [] };
			jobMap.set(id, job);
		}
		job.props.push({ prop: match[3] ?? '', entry });
	}

	const resources: LabelResource[] = Array.from(jobMap.values())
		.sort((a, b) => a.type.localeCompare(b.type) || a.name.localeCompare(b.name))
		.map(({ type, name, props }) => {
			const meta: string[] = [type];
			const jobFields: LabelField[] = [];
			let codeBlock: LabelResource['codeBlock'];

			for (const { prop, entry } of props) {
				const lowerProp = prop.toLowerCase();
				if (lowerProp === 'command') {
					codeBlock = {
						kind: 'command',
						value: entry.value,
						rawKey: entry.key
					};
					continue;
				}
				if (lowerProp === 'schedule') {
					meta.push(entry.value);
					continue;
				}
				jobFields.push({
					label: resolveFieldLabel(prop, entry.key),
					rawKey: entry.key,
					value: formatFieldValue(entry.key, prop, entry.value, iconCatalog)
				});
			}

			return {
				id: `${type}:${name}`,
				kind: 'job',
				name,
				meta,
				codeBlock,
				fields: jobFields
			};
		});

	return { id: 'ofelia', fields, resources };
}

function caddyAddressToUrl(address: string): string | null {
	const value = address.trim();
	if (!value || value.includes('@')) return null;

	let rest = value;
	let scheme: 'http' | 'https' = 'http';

	if (/^https?:\/\//i.test(rest)) {
		scheme = /^http:\/\//i.test(rest) ? 'http' : 'https';
		rest = rest.replace(/^https?:\/\//i, '');
	} else if (/^[a-z][a-z0-9+.-]*:/i.test(rest)) {
		return null;
	}

	if (rest.split(/[/?#]/, 1)[0]!.includes('*')) return null;

	let url: URL;
	try {
		url = new URL(`${scheme}://${rest}`);
	} catch {
		return null;
	}
	if (!url.hostname) return null;

	if (!/^https?:\/\//i.test(value)) {
		const portMatch = rest.match(/:(\d+)\/?$/);
		if (portMatch?.[1] === '80') {
			try {
				url = new URL(`http://${rest}`);
			} catch {
				return null;
			}
		}
	}

	return url.href;
}

function caddyAddressEntries(raw: string): Array<{ address: string; url: string | null }> {
	return raw
		.trim()
		.split(/\s+/)
		.filter(Boolean)
		.map((address) => ({ address, url: caddyAddressToUrl(address) }));
}

function caddyUpstreamLinks(value: string): Array<{ label: string; href: string }> {
	const links: Array<{ label: string; href: string }> = [];
	const seen = new Set<string>();

	for (const token of value.trim().split(/\s+/).filter(Boolean)) {
		if (token.startsWith('{{')) continue;

		const direct = toSafeHttpUrl(token);
		if (direct) {
			if (!seen.has(direct)) {
				seen.add(direct);
				links.push({ label: direct, href: direct });
			}
			continue;
		}

		const isHostPort = /^[a-z0-9.-]+(:\d+)?$/i.test(token) || /^\[[0-9a-f:]+\](:\d+)?$/i.test(token);
		if (!isHostPort) continue;

		const normalized = toSafeHttpUrl(`http://${token}`);
		if (normalized && !seen.has(normalized)) {
			seen.add(normalized);
			links.push({ label: normalized, href: normalized });
		}
	}

	return links;
}

type CaddySite = {
	siteKey: string;
	addresses: LabelEntry[];
	props: Array<{ prop: string; entry: LabelEntry }>;
};

function parseCaddyKey(key: string): { siteKey: string; segments: string[] } | null {
	const match = CADDY_KEY_RE.exec(key);
	if (!match) return null;
	return {
		siteKey: match[1]!.toLowerCase(),
		segments: match[2] ? match[2].split('.') : []
	};
}

function parseCaddyGroup(entries: LabelEntry[], iconCatalog: NonNullable<UserPreferences['iconCatalog']>): LabelGroup {
	const fields: LabelField[] = [];
	const sites = new Map<string, CaddySite>();

	const getSite = (siteKey: string): CaddySite => {
		let site = sites.get(siteKey);
		if (!site) {
			site = { siteKey, addresses: [], props: [] };
			sites.set(siteKey, site);
		}
		return site;
	};

	for (const entry of entries) {
		const parsed = parseCaddyKey(entry.key);
		if (!parsed) {
			const suffix = entry.key.slice('caddy'.length);
			fields.push({
				label: resolveFieldLabel(suffix, entry.key),
				rawKey: entry.key,
				value: formatFieldValue(entry.key, suffix, entry.value, iconCatalog)
			});
			continue;
		}

		const site = getSite(parsed.siteKey);
		if (parsed.segments.length === 0) {
			site.addresses.push(entry);
			continue;
		}
		site.props.push({ prop: parsed.segments.join('.'), entry });
	}

	// Pre-process each site: extract usable addresses and resolve the reverse proxy.
	const siteResources = new Map<
		string,
		{
			siteKey: string;
			name: string;
			addresses: Array<{
				address: string;
				url: string | null;
				rawKey: string;
				entryKey: string;
			}>;
			reverseProxy?: LabelEntry;
			reverseProxyProps: Array<{ prop: string; entry: LabelEntry }>;
			directives: Array<{ prop: string; entry: LabelEntry }>;
		}
	>();

	for (const site of sites.values()) {
		const addresses: Array<{
			address: string;
			url: string | null;
			rawKey: string;
			entryKey: string;
		}> = [];
		let name = site.siteKey;

		for (const entry of site.addresses) {
			const entryAddresses = caddyAddressEntries(entry.value);
			const usable = entryAddresses.filter((a) => a.url !== null);
			if (usable.length > 0) {
				name = usable[0]!.address;
			}
			for (const [index, addr] of entryAddresses.entries()) {
				const rawKey = entryAddresses.length === 1 ? entry.key : `${entry.key}#${index}`;
				addresses.push({
					address: addr.address,
					url: addr.url,
					rawKey,
					entryKey: entry.key
				});
			}
		}

		let reverseProxy: LabelEntry | undefined;
		const reverseProxyProps: Array<{ prop: string; entry: LabelEntry }> = [];
		const directives: Array<{ prop: string; entry: LabelEntry }> = [];

		for (const { prop, entry } of site.props) {
			const lower = prop.toLowerCase();
			if (lower === 'reverse_proxy') {
				reverseProxy = entry;
			} else if (lower === 'upstream' || lower.endsWith('.upstream')) {
				reverseProxyProps.push({ prop, entry });
			} else {
				directives.push({ prop, entry });
			}
		}

		siteResources.set(site.siteKey, {
			siteKey: site.siteKey,
			name,
			addresses,
			reverseProxy,
			reverseProxyProps,
			directives
		});
	}

	const resources: LabelResource[] = Array.from(siteResources.values())
		.sort((a, b) => a.siteKey.localeCompare(b.siteKey))
		.map(({ siteKey, name, addresses, reverseProxy, reverseProxyProps, directives }) => {
			const resourceFields: LabelField[] = [];

			const urlAddresses = addresses.filter((a) => a.url);
			const otherAddresses = addresses.filter((a) => !a.url);

			if (urlAddresses.length > 0) {
				resourceFields.push({
					label: m.caddy_urls(),
					rawKey: urlAddresses.map((a) => a.rawKey).join(', '),
					value: {
						kind: 'urls',
						items: urlAddresses.map((a) => ({
							href: a.url!,
							display: a.url!
						}))
					}
				});
			}

			for (const { address, rawKey, entryKey } of otherAddresses) {
				resourceFields.push({
					label: resolveFieldLabel('', entryKey),
					rawKey,
					value: formatFieldValue(entryKey, '', address, iconCatalog)
				});
			}

			let codeBlock: LabelResource['codeBlock'];
			let codeBlockRawKey: string | undefined;

			if (reverseProxy) {
				codeBlock = {
					kind: 'rule',
					value: reverseProxy.value,
					rawKey: reverseProxy.key
				};
				codeBlock.links = caddyUpstreamLinks(reverseProxy.value);
				codeBlockRawKey = reverseProxy.key;
			} else {
				const upstreamProp = reverseProxyProps.find(({ prop }) => {
					const lower = prop.toLowerCase();
					return lower === 'upstream' || lower.endsWith('.upstream');
				});
				if (upstreamProp) {
					codeBlock = {
						kind: 'rule',
						value: upstreamProp.entry.value,
						rawKey: upstreamProp.entry.key
					};
					codeBlock.links = caddyUpstreamLinks(upstreamProp.entry.value);
					codeBlockRawKey = upstreamProp.entry.key;
				}
			}

			for (const { prop, entry } of reverseProxyProps) {
				if (entry.key === codeBlockRawKey) continue;
				resourceFields.push({
					label: resolveFieldLabel(prop, entry.key),
					rawKey: entry.key,
					value: formatFieldValue(entry.key, prop, entry.value, iconCatalog)
				});
			}

			const headerUpDirectives = directives.filter(({ prop }) =>
				/^(?:reverse_proxy\.)?header_up(?:_\d+)?$/i.test(prop)
			);
			const otherDirectives = directives.filter(({ prop }) => !/^(?:reverse_proxy\.)?header_up(?:_\d+)?$/i.test(prop));

			if (headerUpDirectives.length > 0) {
				resourceFields.push({
					label: m.caddy_request_headers(),
					rawKey: headerUpDirectives.map(({ entry }) => entry.key).join(', '),
					value: {
						kind: 'code',
						code: headerUpDirectives.map(({ entry }) => entry.value).join(', ')
					}
				});
			}

			for (const { prop, entry } of otherDirectives) {
				resourceFields.push({
					label: resolveFieldLabel(prop, entry.key),
					rawKey: entry.key,
					value: formatFieldValue(entry.key, prop, entry.value, iconCatalog)
				});
			}

			const meta: string[] = [];
			if (reverseProxy || reverseProxyProps.length > 0) {
				meta.push(m.reverse_proxy());
			}

			return {
				id: `caddy:${siteKey}`,
				kind: 'router',
				name,
				meta,
				codeBlock,
				fields: resourceFields
			};
		});

	return { id: 'caddy', fields, resources };
}

function buildPangolinLink(
	fullDomain: string,
	protocol: string | undefined,
	containerPort?: string
): { label: string; href: string; containerPort?: string } | null {
	const domain = fullDomain
		.trim()
		.replace(/^https?:\/\//i, '')
		.replace(/\/+$/, '');
	if (!domain || domain.includes('@')) return null;
	if (protocol === 'tcp' || protocol === 'udp') return null;

	const proto = protocol === 'http' || protocol === 'https' ? protocol : null;
	if (!proto) return null;
	const href = toSafeHttpUrl(`${proto}://${domain}`);
	if (!href) return null;

	return {
		label: href,
		href,
		...(containerPort ? { containerPort } : {})
	};
}

function parsePangolinGroup(
	entries: LabelEntry[],
	iconCatalog: NonNullable<UserPreferences['iconCatalog']>
): LabelGroup {
	const fields: LabelField[] = [];
	type Bucket = {
		type: 'public' | 'private';
		name: string;
		props: Array<{ prop: string; entry: LabelEntry }>;
	};
	const buckets = new Map<string, Bucket>();

	for (const entry of entries) {
		const match = PANGOLIN_RESOURCE_REGEX.exec(entry.key);
		if (!match) {
			const suffix = entry.key.slice('pangolin'.length);
			fields.push({
				label: resolveFieldLabel(suffix, entry.key),
				rawKey: entry.key,
				value: formatFieldValue(entry.key, suffix, entry.value, iconCatalog)
			});
			continue;
		}

		const type = PANGOLIN_PREFIX_TYPES[match[1]!.toLowerCase()] ?? 'public';
		const name = match[2]!;
		const prop = match[3]!;
		const bucketKey = `${type}\u0000${name.toLowerCase()}`;

		let bucket = buckets.get(bucketKey);
		if (!bucket) {
			bucket = { type, name, props: [] };
			buckets.set(bucketKey, bucket);
		}
		bucket.props.push({ prop, entry });
	}

	const resources: LabelResource[] = Array.from(buckets.values())
		.sort((a, b) => a.type.localeCompare(b.type) || a.name.localeCompare(b.name))
		.map((bucket) => {
			const resourceFields: LabelField[] = [];
			let fullDomain: string | undefined;
			let fullDomainKey: string | undefined;
			let protocol: string | undefined;
			let displayName: string | undefined;
			let targetPort: string | undefined;

			for (const { prop, entry } of bucket.props) {
				const lowerProp = prop.toLowerCase();

				if (lowerProp === 'name') {
					const trimmed = entry.value.trim();
					if (trimmed) displayName = trimmed;
					continue;
				}
				if (lowerProp === 'full-domain') {
					fullDomain = entry.value;
					fullDomainKey = entry.key;
					continue;
				}
				if (lowerProp === 'protocol') {
					const trimmed = entry.value.trim().toLowerCase();
					protocol = trimmed || undefined;
					continue;
				}
				if (targetPort === undefined && /^targets\[\d+\]\.port$/i.test(prop) && /^\d+$/.test(entry.value.trim())) {
					targetPort = entry.value.trim();
				}

				resourceFields.push({
					label: resolveFieldLabel(prop, entry.key),
					rawKey: entry.key,
					value: formatFieldValue(entry.key, prop, entry.value, iconCatalog)
				});
			}

			const meta: string[] = [bucket.type === 'private' ? 'Private' : 'Public'];
			if (protocol) meta.push(protocol.toUpperCase());

			let codeBlock: LabelResource['codeBlock'];
			const normalizedDomain = fullDomain
				?.trim()
				.replace(/^https?:\/\//i, '')
				.replace(/\/+$/, '');
			if (normalizedDomain) {
				codeBlock = {
					kind: 'rule',
					value: normalizedDomain,
					rawKey: fullDomainKey!
				};
				const link = buildPangolinLink(normalizedDomain, protocol, targetPort);
				if (link) codeBlock.links = [link];
			}

			return {
				id: `pangolin:${bucket.type}:${bucket.name.toLowerCase()}`,
				kind: 'router',
				name: displayName ?? bucket.name,
				meta,
				codeBlock,
				fields: resourceFields
			};
		});

	return { id: 'pangolin', fields, resources };
}

export function parseWellKnownLabels(
	labels: Record<string, string> | null | undefined,
	iconCatalog: NonNullable<UserPreferences['iconCatalog']> = 'selfhst'
): ParsedLabelsResult {
	const raw: LabelEntry[] = Object.entries(labels ?? {})
		.map(([key, value]) => ({ key, value: value == null ? '' : String(value) }))
		.sort((a, b) => a.key.localeCompare(b.key));

	const grouped = new Map<LabelGroupId, LabelEntry[]>();
	const other: LabelEntry[] = [];

	for (const entry of raw) {
		const lower = entry.key.toLowerCase();
		let groupId: LabelGroupId | null = null;
		if (lower.startsWith('traefik.')) {
			groupId = 'traefik';
		} else if (/^caddy(?:_\d+)?(\.|$)/.test(lower)) {
			groupId = 'caddy';
		} else if (lower.startsWith('pangolin.')) {
			groupId = 'pangolin';
		} else if (lower.startsWith('ofelia.')) {
			groupId = 'ofelia';
		} else {
			groupId = STRUCTURED_RULES.find((rule) => rule.matches(lower))?.id ?? null;
		}
		if (!groupId) {
			other.push(entry);
			continue;
		}
		const list = grouped.get(groupId) ?? [];
		list.push(entry);
		grouped.set(groupId, list);
	}

	const groups: LabelGroup[] = [];
	const traefikEntries = grouped.get('traefik');
	if (traefikEntries) groups.push(parseTraefikGroup(traefikEntries, iconCatalog));

	const caddyEntries = grouped.get('caddy');
	if (caddyEntries) groups.push(parseCaddyGroup(caddyEntries, iconCatalog));

	const pangolinEntries = grouped.get('pangolin');
	if (pangolinEntries) groups.push(parsePangolinGroup(pangolinEntries, iconCatalog));

	for (const rule of STRUCTURED_RULES) {
		const list = grouped.get(rule.id);
		if (list) groups.push(parseStructuredGroup(rule, list, iconCatalog));
	}

	const ofeliaEntries = grouped.get('ofelia');
	if (ofeliaEntries) groups.push(parseOfeliaGroup(ofeliaEntries, iconCatalog));

	return { groups, other };
}
