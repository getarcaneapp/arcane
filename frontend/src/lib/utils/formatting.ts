import Convert from 'ansi-to-html';
import stripAnsi from 'strip-ansi';
import { config } from 'zod/v4/core';
import en from 'zod/v4/locales/en.js';

import { getLocale, setLocale as setParaglideLocale, type Locale } from '#lib/paraglide/runtime.js';
import { timeFormatStore } from '#lib/stores/time-format.store.svelte.js';
import { loadCatalog } from '#lib/utils/message-catalog.js';
import { tryCatch } from '#lib/utils/try-catch.js';

export function capitalizeFirstLetter(string: string): string {
	if (!string) return '';
	return string.charAt(0).toUpperCase() + string.slice(1);
}

export function firstLine(value: string | undefined): string {
	return value?.split('\n')[0]?.trim() ?? '';
}

export function truncateString(str: string | undefined, maxLength: number): string {
	if (!str) return '';
	if (str.length <= maxLength) {
		return str;
	}
	return str.substring(0, maxLength - 3) + '...';
}

export function truncateImageDigest(image: string): string {
	const [name, digest] = image.split('@sha256:');
	return digest === undefined ? image : `${name}@sha256:${digest.slice(0, 7)}`;
}

export function withOccurrenceKeys(values?: readonly string[] | null) {
	const occurrences = new Map<string, number>();
	return (values ?? []).map((value) => {
		const occurrence = occurrences.get(value) ?? 0;
		occurrences.set(value, occurrence + 1);
		return { value, key: JSON.stringify([value, occurrence]) };
	});
}

const sensitiveEnvKeyParts = new Set([
	'SECRET',
	'PASSWORD',
	'PASSWD',
	'PASS',
	'PWD',
	'TOKEN',
	'KEY',
	'APIKEY',
	'PRIVATE',
	'CREDENTIAL',
	'CREDENTIALS',
	'AUTH',
	'DSN',
	'SALT',
	'COOKIE',
	'SESSION'
]);

export function isSensitiveEnvKey(key: string, value: string): boolean {
	const upperKey = key.toUpperCase();
	if (['_FILE', '_PATH', '_DIR'].some((suffix) => upperKey.endsWith(suffix))) return false;
	if (value.includes('://') && value.includes('@')) return true;
	return upperKey.split('_').some((part) => sensitiveEnvKeyParts.has(part));
}

// --- Byte formatting (MIT, TJ Holowaychuk / Jed Watson) ---

export type BytesFormatOptions = {
	decimalPlaces?: number;
	fixedDecimals?: boolean;
	thousandsSeparator?: string;
	unit?: string;
	unitSeparator?: string;
};

export type BytesValue = string | number;

const formatThousandsRegExp = /\B(?=(\d{3})+(?!\d))/g;
const formatDecimalsRegExp = /(?:\.0*|(\.[^0]+)0+)$/;

const bytesUnitMap = {
	b: 1,
	kb: 1 << 10,
	mb: 1 << 20,
	gb: 1 << 30,
	tb: Math.pow(1024, 4),
	pb: Math.pow(1024, 5)
} as const;

const parseBytesRegExp = /^((-|\+)?(\d+(?:\.\d+)?)) *(kb|mb|gb|tb|pb)$/i;

type BytesFunction = {
	(value: string, options?: BytesFormatOptions): number | null;
	(value: number, options?: BytesFormatOptions): string | null;
	(value: BytesValue, options?: BytesFormatOptions): string | number | null;
	format: typeof formatBytes;
	parse: typeof parseBytes;
};

function bytesImpl(value: string, options?: BytesFormatOptions): number | null;
function bytesImpl(value: number, options?: BytesFormatOptions): string | null;
function bytesImpl(value: BytesValue, options?: BytesFormatOptions): string | number | null {
	if (typeof value === 'string') {
		return parseBytes(value);
	}

	if (typeof value === 'number') {
		return formatBytes(value, options);
	}

	return null;
}

function formatBytes(value: number, options?: BytesFormatOptions): string | null {
	if (!Number.isFinite(value)) {
		return null;
	}

	const magnitude = Math.abs(value);
	const thousandsSeparator = options?.thousandsSeparator ?? '';
	const unitSeparator = options?.unitSeparator ?? ' ';
	const decimalPlaces = options?.decimalPlaces !== undefined ? options.decimalPlaces : 2;
	const fixedDecimals = Boolean(options?.fixedDecimals);
	let unit = options?.unit ?? '';

	const normalizedUnit = unit.toLowerCase() as keyof typeof bytesUnitMap;
	if (!unit || !bytesUnitMap[normalizedUnit]) {
		unit =
			(Object.keys(bytesUnitMap) as (keyof typeof bytesUnitMap)[])
				.findLast((candidate) => magnitude >= bytesUnitMap[candidate])
				?.toUpperCase() ?? 'B';
	}

	const divisor = bytesUnitMap[unit.toLowerCase() as keyof typeof bytesUnitMap];
	const val = value / divisor;
	let str = val.toFixed(decimalPlaces);

	if (!fixedDecimals) {
		str = str.replace(formatDecimalsRegExp, '$1');
	}

	if (thousandsSeparator) {
		str = str
			.split('.')
			.map((part, index) => (index === 0 ? part.replace(formatThousandsRegExp, thousandsSeparator) : part))
			.join('.');
	}

	return str + unitSeparator + unit;
}

function parseBytes(val: string | number): number | null {
	if (typeof val === 'number' && !Number.isNaN(val)) {
		return val;
	}

	if (typeof val !== 'string') {
		return null;
	}

	const results = parseBytesRegExp.exec(val);
	let floatValue: number;
	let unit: keyof typeof bytesUnitMap;

	if (!results) {
		floatValue = Number.parseInt(val, 10);
		unit = 'b';
	} else {
		const numericValue = results[1];
		const matchedUnit = results[4];
		if (!numericValue || !matchedUnit) {
			return null;
		}

		floatValue = Number.parseFloat(numericValue);
		unit = matchedUnit.toLowerCase() as keyof typeof bytesUnitMap;
	}

	if (Number.isNaN(floatValue)) {
		return null;
	}

	return Math.floor(bytesUnitMap[unit] * floatValue);
}

const bytesWithHelpers = bytesImpl as BytesFunction;
bytesWithHelpers.format = formatBytes;
bytesWithHelpers.parse = parseBytes;

export const bytes = bytesWithHelpers;

export type InstantInput = Temporal.Instant | string | null | undefined;

type DateDisplayStyle = 'short' | 'medium' | 'month-day';

type AbsoluteDateTimeFormatOptions = {
	dateStyle?: DateDisplayStyle;
	includeSeconds?: boolean;
	timeZone?: string;
};

type RelativeTimeFormatOptions = {
	base?: InstantInput;
	past?: boolean;
};

type RelativeTimeUnit = 'second' | 'minute' | 'hour' | 'day' | 'month' | 'year';

type RelativeTimeValue = {
	unit: RelativeTimeUnit;
	value: number;
};

const dateTimeFormatterCache = new Map<string, Intl.DateTimeFormat>();
const relativeTimeFormatterCache = new Map<string, Intl.RelativeTimeFormat>();
const elapsedTimeFormatterCache = new Map<string, Intl.NumberFormat>();

const dateFormatOptions: Record<DateDisplayStyle, Intl.DateTimeFormatOptions> = {
	short: { day: 'numeric', month: 'numeric', year: 'numeric' },
	medium: { day: 'numeric', month: 'short', year: 'numeric' },
	'month-day': { day: 'numeric', month: 'short' }
};

export function parseInstant(value: InstantInput): Temporal.Instant | null {
	if (!value) return null;
	if (typeof value !== 'string') return value;

	const normalized = value.trim();
	// Docker zero-values missing timestamps as 0001-01-01T00:00:00Z.
	if (!normalized || normalized.startsWith('0001-01-01')) return null;

	try {
		return Temporal.Instant.from(normalized);
	} catch {
		// Third-party-shaped timestamps (offset-less, date-only, human-readable)
		// that strict ISO parsing rejects but Date historically accepted.
		const epochMs = Date.parse(normalized);
		return Number.isNaN(epochMs) ? null : Temporal.Instant.fromEpochMilliseconds(epochMs);
	}
}

export function instantEpochMilliseconds(value: InstantInput): number | null {
	return parseInstant(value)?.epochMilliseconds ?? null;
}

export function nowInstantString(): string {
	return Temporal.Now.instant().toString({ smallestUnit: 'millisecond' });
}

const localTimeZoneId = new Intl.DateTimeFormat().resolvedOptions().timeZone;

export function plainDateFromInstant(value: InstantInput, timeZone = localTimeZoneId): Temporal.PlainDate | undefined {
	return parseInstant(value)?.toZonedDateTimeISO(timeZone).toPlainDate();
}

export function plainDateToInstantString(value: Temporal.PlainDate, timeZone = localTimeZoneId): string {
	return value.toZonedDateTime({ timeZone, plainTime: '00:00' }).toInstant().toString({ smallestUnit: 'millisecond' });
}

function dateTimeFormatter(
	dateStyle: DateDisplayStyle | undefined,
	includeTime: boolean,
	includeSeconds: boolean,
	timeZone: string
): Intl.DateTimeFormat {
	const locale = getLocale();
	const timeFormat = timeFormatStore.current;
	const key = `${locale}|${timeZone}|${dateStyle ?? 'none'}|${includeTime}|${includeSeconds}|${timeFormat}`;
	const cached = dateTimeFormatterCache.get(key);
	if (cached) return cached;

	const options: Intl.DateTimeFormatOptions = {
		...(dateStyle ? dateFormatOptions[dateStyle] : {}),
		timeZone
	};

	if (includeTime) {
		options.hour = 'numeric';
		options.minute = '2-digit';
		if (includeSeconds) options.second = '2-digit';
		if (timeFormat === '12h') options.hour12 = true;
		if (timeFormat === '24h') options.hour12 = false;
	}

	const formatter = new Intl.DateTimeFormat(locale, options);
	dateTimeFormatterCache.set(key, formatter);
	return formatter;
}

function formatAbsoluteDateTime(
	value: InstantInput,
	options: AbsoluteDateTimeFormatOptions,
	includeTime: boolean
): string {
	const instant = parseInstant(value);
	if (!instant) return '';

	const timeZone = options.timeZone ?? localTimeZoneId;
	const formatter = dateTimeFormatter(options.dateStyle, includeTime, options.includeSeconds ?? true, timeZone);
	return formatter.format(instant.epochMilliseconds);
}

export function formatDate(
	value: InstantInput,
	options: Pick<AbsoluteDateTimeFormatOptions, 'dateStyle' | 'timeZone'> = { dateStyle: 'medium' }
): string {
	return formatAbsoluteDateTime(value, { ...options, dateStyle: options.dateStyle ?? 'medium' }, false);
}

export function formatDateTime(
	value: InstantInput,
	options: AbsoluteDateTimeFormatOptions = { dateStyle: 'medium', includeSeconds: true }
): string {
	return formatAbsoluteDateTime(value, { ...options, dateStyle: options.dateStyle ?? 'medium' }, true);
}

export function formatDateTimeShort(value: InstantInput): string {
	return formatAbsoluteDateTime(value, { dateStyle: 'medium', includeSeconds: false }, true);
}

export function formatOptionalDateTime(value: InstantInput, fallback = '—'): string {
	if (!value) return fallback;
	return formatDateTime(value) || fallback;
}

export function isPastDate(value: InstantInput): boolean {
	const instant = parseInstant(value);
	return instant ? Temporal.Instant.compare(instant, Temporal.Now.instant()) < 0 : false;
}

export function formatTime(value: InstantInput, options: { includeSeconds?: boolean } = {}): string {
	return formatAbsoluteDateTime(value, { includeSeconds: options.includeSeconds ?? true }, true);
}

function relativeTimeValue(target: Temporal.Instant, base: Temporal.Instant): RelativeTimeValue {
	const deltaSeconds = (target.epochMilliseconds - base.epochMilliseconds) / 1000;
	const magnitude = Math.abs(deltaSeconds);
	const direction = Math.sign(deltaSeconds) || 1;
	// Math.round rounds halves toward +Infinity, which would make past deltas
	// round differently than future ones; round the magnitude and reapply the sign.
	const round = (value: number) => direction * Math.round(magnitude / value);

	// Past sub-30s deltas read as "now"; future ones keep their direction so a
	// pending run never looks like it already happened.
	if (magnitude < 30) return { unit: 'second', value: direction > 0 ? Math.max(1, Math.round(magnitude)) : 0 };
	if (magnitude < 90) return { unit: 'minute', value: direction };
	if (magnitude < 45 * 60) return { unit: 'minute', value: round(60) };
	if (magnitude < 90 * 60) return { unit: 'hour', value: direction };
	if (magnitude < 22 * 60 * 60) return { unit: 'hour', value: round(60 * 60) };
	if (magnitude < 36 * 60 * 60) return { unit: 'day', value: direction };
	if (magnitude < 26 * 24 * 60 * 60) return { unit: 'day', value: round(24 * 60 * 60) };
	if (magnitude < 45 * 24 * 60 * 60) return { unit: 'month', value: direction };
	if (magnitude < 320 * 24 * 60 * 60) {
		return { unit: 'month', value: round(30.4375 * 24 * 60 * 60) };
	}
	if (magnitude < 548 * 24 * 60 * 60) return { unit: 'year', value: direction };
	return { unit: 'year', value: round(365.2425 * 24 * 60 * 60) };
}

function relativeTimeFormatter(numeric: 'always' | 'auto'): Intl.RelativeTimeFormat {
	const locale = getLocale();
	const key = `${locale}|${numeric}`;
	const cached = relativeTimeFormatterCache.get(key);
	if (cached) return cached;

	const formatter = new Intl.RelativeTimeFormat(locale, { numeric });
	relativeTimeFormatterCache.set(key, formatter);
	return formatter;
}

function relativeTimeContext(value: InstantInput, options: RelativeTimeFormatOptions) {
	const target = parseInstant(value);
	const base = options.base ? parseInstant(options.base) : Temporal.Now.instant();
	if (!target || !base) return null;
	return { target, base, relative: relativeTimeValue(target, base) };
}

export function formatRelativeTime(value: InstantInput, options: RelativeTimeFormatOptions = {}): string {
	const context = relativeTimeContext(value, options);
	if (!context) return '';
	const { relative } = context;
	if (options.past && relative.value > 0) return relativeTimeFormatter('auto').format(0, 'second');
	const numeric = relative.value === 0 ? 'auto' : 'always';
	return relativeTimeFormatter(numeric).format(relative.value, relative.unit);
}

function elapsedTimeFormatter(unit: RelativeTimeUnit, unitDisplay: 'long' | 'narrow' = 'long'): Intl.NumberFormat {
	const locale = getLocale();
	const key = `${locale}|${unit}|${unitDisplay}`;
	const cached = elapsedTimeFormatterCache.get(key);
	if (cached) return cached;

	const formatter = new Intl.NumberFormat(locale, {
		style: 'unit',
		unit,
		unitDisplay
	});
	elapsedTimeFormatterCache.set(key, formatter);
	return formatter;
}

export function formatElapsedTime(value: InstantInput, options: RelativeTimeFormatOptions = {}): string {
	const context = relativeTimeContext(value, options);
	if (!context) return '';
	const { target, base, relative } = context;
	if (relative.value !== 0) return elapsedTimeFormatter(relative.unit).format(Math.abs(relative.value));
	const elapsedSeconds = Math.round(Math.abs(target.epochMilliseconds - base.epochMilliseconds) / 1000);
	return elapsedTimeFormatter(relative.unit).format(elapsedSeconds);
}

export function formatShortElapsedTime(value: InstantInput, base: InstantInput): string {
	const context = relativeTimeContext(value, { base });
	if (!context) return '';
	const seconds = Math.max(0, Math.floor((context.base.epochMilliseconds - context.target.epochMilliseconds) / 1000));
	if (seconds < 60) return elapsedTimeFormatter('second', 'narrow').format(seconds);
	if (seconds < 60 * 60) return elapsedTimeFormatter('minute', 'narrow').format(Math.floor(seconds / 60));
	return elapsedTimeFormatter('hour', 'narrow').format(Math.floor(seconds / (60 * 60)));
}

const zodLocaleLoaders: Record<Exclude<Locale, 'en'>, () => Promise<{ default: typeof en }>> = {
	cs: () => import('zod/v4/locales/cs.js'),
	da: () => import('zod/v4/locales/da.js'),
	de: () => import('zod/v4/locales/de.js'),
	el: () => import('zod/v4/locales/el.js'),
	eo: () => import('zod/v4/locales/eo.js'),
	es: () => import('zod/v4/locales/es.js'),
	fr: () => import('zod/v4/locales/fr.js'),
	hu: () => import('zod/v4/locales/hu.js'),
	id: () => import('zod/v4/locales/id.js'),
	it: () => import('zod/v4/locales/it.js'),
	ja: () => import('zod/v4/locales/ja.js'),
	ko: () => import('zod/v4/locales/ko.js'),
	nl: () => import('zod/v4/locales/nl.js'),
	pl: () => import('zod/v4/locales/pl.js'),
	'pt-BR': () => import('zod/v4/locales/pt-BR.js'),
	'pt-PT': () => import('zod/v4/locales/pt.js'),
	ru: () => import('zod/v4/locales/ru.js'),
	sv: () => import('zod/v4/locales/sv.js'),
	tr: () => import('zod/v4/locales/tr.js'),
	uk: () => import('zod/v4/locales/uk.js'),
	vi: () => import('zod/v4/locales/vi.js'),
	'zh-CN': () => import('zod/v4/locales/zh-CN.js'),
	'zh-TW': () => import('zod/v4/locales/zh-TW.js')
};

export async function setLocale(locale: Locale, reload = true) {
	if (!reload) {
		const loaded = await tryCatch(loadCatalog(locale));
		if (loaded.error !== null) {
			console.warn(`Failed to load messages for ${locale}:`, loaded.error);
			return;
		}
	}

	if (locale === 'en') {
		config(en());
	} else {
		const loadLocale = zodLocaleLoaders[locale];
		if (loadLocale) {
			void loadLocale()
				.then((zodLocale) => config(zodLocale.default()))
				.catch((error: unknown) => console.warn(`Failed to load zod locale for ${locale}:`, error));
		}
	}

	void setParaglideLocale(locale, { reload });
	document.documentElement.lang = locale;
}

const ansiConverter = new Convert({
	fg: '#e4e4e7',
	bg: '#000000',
	newline: false,
	escapeXML: true,
	stream: false,
	colors: {
		0: '#18181b',
		1: '#ef4444',
		2: '#22c55e',
		3: '#eab308',
		4: '#3b82f6',
		5: '#a855f7',
		6: '#06b6d4',
		7: '#f4f4f5',
		8: '#71717a',
		9: '#f87171',
		10: '#4ade80',
		11: '#facc15',
		12: '#60a5fa',
		13: '#c084fc',
		14: '#22d3ee',
		15: '#fafafa'
	}
});

export function ansiToHtml(text: string): string {
	if (!text) return '';
	return ansiConverter.toHtml(text);
}

const LOOSE_ANSI_MARKER_SEQUENCE = /\[(?:\d{1,3}(?:;\d{1,3})*)m/g;

export function sanitizeLogText(input: string): string {
	return stripAnsi(input.replaceAll('\r', '')).replace(LOOSE_ANSI_MARKER_SEQUENCE, '').trimEnd();
}
