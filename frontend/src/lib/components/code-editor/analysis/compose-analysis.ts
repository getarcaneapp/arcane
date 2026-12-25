import type { Diagnostic } from '@codemirror/lint';
import type { Text } from '@codemirror/state';
import type { EditorView } from '@codemirror/view';
import type { ErrorObject } from 'ajv';
import {
	LineCounter,
	isMap,
	isPair,
	isScalar,
	isSeq,
	parseDocument,
	type ParsedNode,
	type Scalar,
	type Pair,
	type YAMLMap
} from 'yaml';

import type { ComposeSchemaContext } from './compose-schema';
import type { AnalysisResult, EditorContext, OutlineItem } from './types';
import { resolveVariableSource } from './vars-analysis';

const MAX_SCHEMA_DIAGNOSTICS_DEFAULT = 30;
const TAB_INDENT_REGEX = /(^|\n)(\t+)/g;
const VARIABLE_TOKEN_REGEX = /\$\{([A-Za-z_][A-Za-z0-9_]*)(?:(?::[-?+])[^}]*)?\}|\$([A-Za-z_][A-Za-z0-9_]*)/g;
const LIST_FIELDS = ['volumes', 'ports', 'env_file', 'dns', 'tmpfs'];

type YamlDocLike = {
	getIn: (path: Array<string | number>, keepScalar?: boolean) => unknown;
	contents?: ParsedNode | null;
	errors: Array<{ message?: string; pos?: [number, number] }>;
	toJS: () => unknown;
};

export type YamlPositionContext = {
	path: Array<string | number>;
	parentPath: Array<string | number>;
	currentKey?: string;
	atKey: boolean;
	keyFrom?: number;
	keyTo?: number;
};

function decodePointerSegment(segment: string): string {
	return segment.replaceAll('~1', '/').replaceAll('~0', '~');
}

function pointerToPath(pointer: string): Array<string | number> {
	if (!pointer) return [];
	return pointer
		.split('/')
		.slice(1)
		.filter((segment) => segment.length > 0)
		.map((segment) => {
			const decoded = decodePointerSegment(segment);
			return String(Number(decoded)) === decoded ? Number(decoded) : decoded;
		});
}

function getObjectValue(source: unknown, key: string): unknown {
	if (!source || typeof source !== 'object' || Array.isArray(source)) return undefined;
	return (source as Record<string, unknown>)[key];
}

function getRange(node: unknown): [number, number] | null {
	if (!node || typeof node !== 'object') return null;
	const range = (node as { range?: [number, number, number] }).range;
	if (!range || range.length < 2) return null;
	return [range[0], range[1]];
}

function containsPosition(node: unknown, position: number): boolean {
	const range = getRange(node);
	if (!range) return false;
	return position >= range[0] && position <= range[1];
}

function scalarToKey(value: unknown): string | null {
	if (!isScalar(value)) return null;
	const scalarValue = (value as Scalar<unknown>).value;
	if (typeof scalarValue === 'string' || typeof scalarValue === 'number') {
		return String(scalarValue);
	}
	return null;
}

function findContextInPair(pair: Pair, position: number, path: Array<string | number>): YamlPositionContext | null {
	const key = scalarToKey(pair.key);
	const keyRange = getRange(pair.key);
	if (key && keyRange && position >= keyRange[0] && position <= keyRange[1]) {
		return {
			path: [...path, key],
			parentPath: [...path],
			currentKey: key,
			atKey: true,
			keyFrom: keyRange[0],
			keyTo: keyRange[1]
		};
	}

	if (key && pair.value && containsPosition(pair.value, position)) {
		const nested = findContextInNode(pair.value as ParsedNode, position, [...path, key]);
		if (nested) return nested;
		return {
			path: [...path, key],
			parentPath: [...path],
			currentKey: key,
			atKey: false,
			keyFrom: keyRange?.[0],
			keyTo: keyRange?.[1]
		};
	}
	return null;
}

function findContextInNode(
	node: ParsedNode | null | undefined,
	position: number,
	path: Array<string | number>
): YamlPositionContext | null {
	if (!node) return null;
	if (!containsPosition(node, position)) return null;

	if (isMap(node)) {
		for (const pair of node.items) {
			if (!isPair(pair)) continue;
			const context = findContextInPair(pair, position, path);
			if (context) return context;
		}
		return { path: [...path], parentPath: [...path], atKey: false };
	}

	if (isSeq(node)) {
		const index = node.items.findIndex((item) => containsPosition(item, position));
		if (index >= 0) {
			return (
				findContextInNode(node.items[index] as ParsedNode, position, [...path, index]) ?? {
					path: [...path, index],
					parentPath: [...path],
					atKey: false
				}
			);
		}
	}

	return {
		path: [...path],
		parentPath: path.slice(0, -1),
		atKey: false
	};
}

const parsedYaml = new WeakMap<Text, { source: string; doc: YamlDocLike }>();

function getParsedYaml(text: Text) {
	const cached = parsedYaml.get(text);
	if (cached) return cached;

	const source = text.toString();
	const doc = parseDocument(source, { lineCounter: new LineCounter(), strict: true, uniqueKeys: false, merge: true });
	const parsed = { source, doc };
	parsedYaml.set(text, parsed);
	return parsed;
}

export function findYamlPositionContext(text: Text, position: number): YamlPositionContext | null {
	const { doc } = getParsedYaml(text);
	return findContextInNode(doc.contents, position, []);
}

function escapeRegExp(value: string): string {
	return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function getNodeRangeByPath(doc: YamlDocLike, path: Array<string | number>): { from: number; to: number } | null {
	const node = doc.getIn(path, true) as { range?: [number, number, number] } | null;
	const range = node?.range;
	if (!range || range.length < 2) return null;
	return {
		from: range[0],
		to: Math.max(range[0] + 1, range[1])
	};
}

function findKeyRangeInSource(source: string, key: string): { from: number; to: number } | null {
	const keyRegex = new RegExp(`^\\s*${escapeRegExp(key)}\\s*:`, 'm');
	const match = keyRegex.exec(source);
	if (!match || match.index < 0) return null;
	return {
		from: match.index,
		to: Math.min(source.length, match.index + Math.max(1, key.length))
	};
}

function toSchemaDiagnostic(error: ErrorObject, doc: YamlDocLike, source: string): Diagnostic | null {
	const path = pointerToPath(error.instancePath || '');
	const params = error.params as Record<string, unknown>;
	const missingProperty = typeof params['missingProperty'] === 'string' ? params['missingProperty'] : null;
	const additionalProperty = typeof params['additionalProperty'] === 'string' ? params['additionalProperty'] : null;

	const range = getNodeRangeByPath(doc, path) ||
		(missingProperty ? findKeyRangeInSource(source, missingProperty) : null) ||
		(additionalProperty ? findKeyRangeInSource(source, additionalProperty) : null) || {
			from: 0,
			to: Math.min(source.length, 1)
		};

	let message = `${error.instancePath || '/'} ${error.message || 'is invalid'}`;
	if (error.keyword === 'required' && missingProperty) {
		message = `Missing required property "${missingProperty}"`;
	}
	if (error.keyword === 'additionalProperties' && additionalProperty) {
		if (additionalProperty === '<<') return null;
		message = `Unsupported property "${additionalProperty}"`;
	}

	return {
		from: range.from,
		to: range.to,
		severity: 'warning',
		message
	};
}

function collectMapDuplicateDiagnostics(node: YAMLMap, diagnostics: Diagnostic[]): number {
	let duplicateCount = 0;
	const seen = new Set<string>();
	for (const item of node.items) {
		if (!isPair(item)) continue;
		const key = scalarToKey(item.key);
		if (key) {
			const keyRange = getRange(item.key);
			if (seen.has(key) && key !== '<<') {
				duplicateCount += 1;
				diagnostics.push({
					from: keyRange?.[0] ?? 0,
					to: Math.max((keyRange?.[0] ?? 0) + 1, keyRange?.[1] ?? 1),
					severity: 'error',
					message: `Duplicate YAML key "${key}"`
				});
			}
			seen.add(key);
		}

		duplicateCount += collectDuplicateKeyDiagnostics(item.value as ParsedNode | null, diagnostics);
	}
	return duplicateCount;
}

function collectDuplicateKeyDiagnostics(node: ParsedNode | null | undefined, diagnostics: Diagnostic[]): number {
	if (!node) return 0;
	let duplicateCount = 0;

	if (isMap(node)) return collectMapDuplicateDiagnostics(node, diagnostics);

	if (isSeq(node)) {
		for (const item of node.items) {
			duplicateCount += collectDuplicateKeyDiagnostics(item as ParsedNode | null, diagnostics);
		}
	}

	return duplicateCount;
}

function buildTabDiagnostics(source: string): Diagnostic[] {
	const diagnostics: Diagnostic[] = [];
	for (const match of source.matchAll(TAB_INDENT_REGEX)) {
		const tabs = match[2] || '';
		const newlineLength = match[1] === '\n' ? 1 : 0;
		const start = (match.index ?? 0) + newlineLength;
		diagnostics.push({
			from: start,
			to: Math.max(start + 1, start + tabs.length),
			severity: 'error',
			message: 'Tabs are not allowed for YAML indentation. Use spaces only.',
			actions: [
				{
					name: 'Convert tabs to spaces',
					apply(view: EditorView, from: number, to: number) {
						const text = view.state.doc.sliceString(from, to);
						view.dispatch({
							changes: {
								from,
								to,
								insert: text.replaceAll('\t', '  ')
							}
						});
					}
				}
			]
		});
	}

	return diagnostics;
}

function addMissingHyphenQuickFix(
	fieldName: string,
	serviceName: string,
	range: { from: number; to: number }
): Diagnostic {
	return {
		from: range.from,
		to: range.to,
		severity: 'error',
		message: `Service "${serviceName}" ${fieldName} must be a list. Prefix each item with '-'.`,
		actions: [
			{
				name: 'Insert list marker',
				apply(view: EditorView) {
					const doc = view.state.doc;
					const fieldLineNumber = doc.lineAt(range.from).number;
					for (let current = fieldLineNumber + 1; current <= doc.lines; current += 1) {
						const line = doc.line(current);
						const trimmed = line.text.trim();
						if (!trimmed) continue;
						if (trimmed.startsWith('-')) return;
						const indentLength = line.text.length - line.text.trimStart().length;
						view.dispatch({
							changes: {
								from: line.from + indentLength,
								insert: '- '
							}
						});
						return;
					}
				}
			}
		]
	};
}

function buildComposeSemanticDiagnostics(parsedValue: unknown, doc: YamlDocLike): Diagnostic[] {
	if (!parsedValue || typeof parsedValue !== 'object' || Array.isArray(parsedValue)) return [];
	const services = getObjectValue(parsedValue, 'services');
	if (!services || typeof services !== 'object' || Array.isArray(services)) return [];

	const diagnostics: Diagnostic[] = [];

	for (const [serviceName, serviceValue] of Object.entries(services as Record<string, unknown>)) {
		if (!serviceValue || typeof serviceValue !== 'object' || Array.isArray(serviceValue)) continue;

		for (const field of LIST_FIELDS) {
			const value = getObjectValue(serviceValue, field);
			if (!value || Array.isArray(value) || typeof value !== 'object') continue;
			const range = getNodeRangeByPath(doc, ['services', serviceName, field]) || { from: 0, to: 1 };
			diagnostics.push(addMissingHyphenQuickFix(field, serviceName, range));
		}
	}

	return diagnostics;
}

function buildOutline(doc: YamlDocLike): OutlineItem[] {
	const outline: OutlineItem[] = [];
	const sections = ['services', 'networks', 'volumes', 'configs', 'secrets'];

	for (const section of sections) {
		const sectionNode = doc.getIn([section], true) as ParsedNode | null | undefined;
		const sectionRange = getRange(sectionNode);
		if (!sectionRange) continue;

		outline.push({
			id: `outline:${section}`,
			label: section,
			path: [section],
			from: sectionRange[0],
			to: Math.max(sectionRange[0] + 1, sectionRange[1]),
			level: 0
		});

		if (!isMap(sectionNode)) continue;

		for (const pair of sectionNode.items) {
			if (!isPair(pair)) continue;
			const key = scalarToKey(pair.key);
			if (key === null) continue;
			const range = getRange(pair.value ?? pair.key);
			if (!range) continue;

			outline.push({
				id: `outline:${section}:${key}`,
				label: key,
				path: [section, key],
				from: range[0],
				to: Math.max(range[0] + 1, range[1]),
				level: 1
			});
		}
	}

	return outline;
}

function findVariableReferenceAtPosition(
	source: string,
	position: number
): { name: string; source: 'env' | 'global' | 'missing' } | null {
	for (const match of source.matchAll(VARIABLE_TOKEN_REGEX)) {
		const name = match[1] || match[2];
		if (!name) continue;
		const whole = match[0] ?? '';
		const from = match.index ?? 0;
		const to = from + whole.length;
		if (position < from || position > to) continue;
		return { name, source: 'missing' };
	}

	return null;
}

function collectSchemaDiagnostics(
	schemaContext: ComposeSchemaContext,
	parsedValue: unknown,
	doc: YamlDocLike,
	source: string,
	limit: number
): Diagnostic[] {
	if (!schemaContext.validate || schemaContext.validate(parsedValue)) return [];
	return (schemaContext.validate.errors ?? [])
		.slice(0, limit)
		.map((error) => toSchemaDiagnostic(error, doc, source))
		.filter((diagnostic): diagnostic is Diagnostic => diagnostic !== null);
}

export async function analyzeComposeContent(
	view: EditorView,
	schemaContext: ComposeSchemaContext,
	_editorContext: EditorContext,
	maxSchemaDiagnostics = MAX_SCHEMA_DIAGNOSTICS_DEFAULT
): Promise<AnalysisResult> {
	const { source, doc } = getParsedYaml(view.state.doc);

	const diagnostics: Diagnostic[] = [];
	diagnostics.push(...buildTabDiagnostics(source));

	for (const error of doc.errors) {
		const start = error.pos?.[0] ?? 0;
		const end = error.pos?.[1] ?? Math.min(source.length, start + 1);
		diagnostics.push({
			from: start,
			to: Math.max(start + 1, end),
			severity: 'error',
			message: error.message || 'YAML syntax error'
		});
	}

	collectDuplicateKeyDiagnostics(doc.contents ?? null, diagnostics);

	let outlineItems: OutlineItem[] = [];

	if (diagnostics.every((item) => item.severity !== 'error')) {
		try {
			const parsedValue = doc.toJS();
			outlineItems = buildOutline(doc);

			diagnostics.push(...collectSchemaDiagnostics(schemaContext, parsedValue, doc, source, maxSchemaDiagnostics));

			diagnostics.push(...buildComposeSemanticDiagnostics(parsedValue, doc));
		} catch {
			diagnostics.push({
				from: 0,
				to: Math.min(1, source.length || 1),
				severity: 'error',
				message: 'YAML parsing failed'
			});
		}
	}

	return {
		diagnostics,
		outlineItems,
		summaryPatch: {}
	};
}

export function resolveVariableSourceAtPosition(
	text: Text,
	position: number,
	editorContext: EditorContext
): { name: string; source: 'env' | 'global' | 'missing' } | null {
	const ref = findVariableReferenceAtPosition(parsedYaml.get(text)?.source ?? text.toString(), position);
	if (!ref) return null;
	const resolved = resolveVariableSource(ref.name, editorContext);
	return {
		name: ref.name,
		source: resolved ?? 'missing'
	};
}
