import { parseWellKnownLabels, toSafeHttpUrl, type ParsedLabelsResult } from './well-known-labels.js';

export { toSafeHttpUrl };

export type ProxyUrl = {
	label: string;
	href: string;
	source?: string;
	resource?: string;
	provider?: string;
	port?: string | null;
	containerPort?: string | null;
	service?: string | null;
};

export type PortLike = {
	hostPort: string | null;
	containerPort: string;
	proto?: string;
	services: string[];
	isPublished: boolean;
};

function isCaddyAddressKey(rawKey: string): boolean {
	return /^caddy(?:_\d+)?(?:#\d+)?$/.test(rawKey);
}

function addProxyUrl(
	urls: ProxyUrl[],
	seen: Set<string>,
	label: string,
	href: string,
	source: string,
	resource: string,
	provider: string,
	port?: string | null,
	containerPort?: string | null,
	service?: string | null
) {
	const safeHref = toSafeHttpUrl(href);
	if (!safeHref) return;

	const key = `${safeHref}|${port ?? ''}|${containerPort ?? ''}|${service ?? ''}`;
	if (seen.has(key)) return;
	seen.add(key);
	urls.push({
		label: label.replace(/^https?:\/\//i, '').replace(/\/+$/, '') || safeHref.replace(/\/+$/, ''),
		href: safeHref,
		source,
		resource,
		provider,
		port,
		containerPort,
		service
	});
}

export function collectProxyUrls(parsed: ParsedLabelsResult): ProxyUrl[] {
	const urls: ProxyUrl[] = [];
	const seen = new Set<string>();

	for (const group of parsed.groups) {
		for (const resource of group.resources) {
			if (group.id === 'caddy') {
				for (const field of resource.fields) {
					if (field.value.kind !== 'url' || !isCaddyAddressKey(field.rawKey)) continue;
					addProxyUrl(
						urls,
						seen,
						field.value.display,
						field.value.href,
						resource.name || group.id,
						resource.name,
						group.id
					);
				}
				continue;
			}

			for (const link of resource.codeBlock?.links ?? []) {
				if (!link.href) continue;
				addProxyUrl(
					urls,
					seen,
					link.label,
					link.href,
					resource.name || group.id,
					resource.name,
					group.id,
					link.port,
					link.containerPort,
					link.service
				);
			}
		}
	}

	return urls;
}

const extractProxyUrlsCache = new WeakMap<Record<string, string>, ProxyUrl[]>();

export function extractProxyUrls(labels: Record<string, string> | null | undefined): ProxyUrl[] {
	if (!labels) return [];

	const cached = extractProxyUrlsCache.get(labels);
	if (cached) return cached;

	const filtered: Record<string, string> = {};
	for (const [key, value] of Object.entries(labels)) {
		const lower = key.toLowerCase();
		if (lower.startsWith('traefik.') || /^caddy(?:_\d+)?(?:\.|$)/.test(lower) || lower.startsWith('pangolin.')) {
			filtered[key] = value;
		}
	}

	const urls = Object.keys(filtered).length === 0 ? [] : collectProxyUrls(parseWellKnownLabels(filtered));

	extractProxyUrlsCache.set(labels, urls);
	return urls;
}

export function portMappingKey(port: PortLike): string {
	return `${port.hostPort ?? ''}:${port.containerPort}${port.proto ? `/${port.proto}` : ''}`;
}

export function urlMatchesPort(url: ProxyUrl, port: PortLike): boolean {
	if (!port.isPublished) return false;

	if (url.port != null && url.port !== '' && String(port.hostPort) !== url.port) return false;
	if (url.containerPort != null && url.containerPort !== '' && port.containerPort !== url.containerPort) {
		return false;
	}
	if (url.service != null && url.service !== '' && !port.services.includes(url.service)) {
		return false;
	}

	return true;
}

export function selectProxyUrls(ports: PortLike[], urls: ProxyUrl[]) {
	const mapped = new Map<string, ProxyUrl[]>();
	const used = new Set<ProxyUrl>();

	for (const url of urls) {
		const hasMetadata =
			(url.port != null && url.port !== '') || (url.containerPort != null && url.containerPort !== '');
		if (!hasMetadata) continue;

		const match = ports.find((port) => urlMatchesPort(url, port));
		if (!match) continue;

		const key = portMappingKey(match);
		const list = mapped.get(key) ?? [];
		list.push(url);
		mapped.set(key, list);
		used.add(url);
	}

	return { mapped, used };
}
