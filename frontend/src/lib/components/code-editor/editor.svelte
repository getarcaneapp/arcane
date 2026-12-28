<script lang="ts" module>
	import { StreamLanguage } from '@codemirror/language';
	import type { Extension } from '@codemirror/state';
	import { SvelteMap } from 'svelte/reactivity';

	import type { CodeLanguage, CodeValidationMode } from './analysis/types';

	const languageValidation: Record<CodeLanguage, CodeValidationMode> = {
		yaml: 'compose',
		env: 'env',
		json: 'none',
		ini: 'none',
		toml: 'none',
		dockerfile: 'none',
		shell: 'none',
		javascript: 'none',
		typescript: 'none',
		markdown: 'none',
		html: 'none',
		systemd: 'none',
		plaintext: 'none'
	};

	const languageExtensionLoaders: Record<CodeLanguage, () => Promise<Extension[]>> = {
		yaml: async () => [(await import('@codemirror/lang-yaml')).yaml()],
		env: async () => [StreamLanguage.define((await import('@codemirror/legacy-modes/mode/properties')).properties)],
		json: async () => [(await import('@codemirror/lang-json')).json()],
		ini: async () => [StreamLanguage.define((await import('./stream-languages')).ini)],
		toml: async () => [StreamLanguage.define((await import('@codemirror/legacy-modes/mode/toml')).toml)],
		dockerfile: async () => [StreamLanguage.define((await import('./stream-languages')).dockerfile)],
		shell: async () => [StreamLanguage.define((await import('@codemirror/legacy-modes/mode/shell')).shell)],
		javascript: async () => [(await import('@codemirror/lang-javascript')).javascript({ jsx: true })],
		typescript: async () => [(await import('@codemirror/lang-javascript')).javascript({ typescript: true, jsx: true })],
		markdown: async () => [(await import('@codemirror/lang-markdown')).markdown()],
		html: async () => [StreamLanguage.define((await import('@codemirror/legacy-modes/mode/xml')).html)],
		systemd: async () => [StreamLanguage.define((await import('@codemirror/legacy-modes/mode/properties')).properties)],
		plaintext: () => Promise.resolve([])
	};

	const loadedLanguageExtensions = new SvelteMap<CodeLanguage, Extension[]>([['plaintext', []]]);
	// oxvelte-disable-next-line svelte/prefer-svelte-reactivity -- Loading a language must not retrigger editor effects.
	const languageExtensionPromises = new Map<CodeLanguage, Promise<Extension[]>>();

	function loadLanguageExtension(lang: CodeLanguage): Promise<Extension[]> {
		const cached = loadedLanguageExtensions.get(lang);
		if (cached) return Promise.resolve(cached);

		let pending = languageExtensionPromises.get(lang);
		if (!pending) {
			pending = languageExtensionLoaders[lang]()
				.then((extensions) => {
					loadedLanguageExtensions.set(lang, extensions);
					return extensions;
				})
				.finally(() => {
					languageExtensionPromises.delete(lang);
				});
			languageExtensionPromises.set(lang, pending);
		}
		return pending;
	}
</script>

<script lang="ts">
	import { acceptCompletion, autocompletion, type Completion, type CompletionContext } from '@codemirror/autocomplete';
	import { foldAll, unfoldAll, foldKeymap, indentUnit } from '@codemirror/language';
	import {
		linter,
		lintGutter,
		nextDiagnostic,
		previousDiagnostic,
		type Diagnostic,
		type LintSource
	} from '@codemirror/lint';
	import { EditorState, Prec } from '@codemirror/state';
	import { keymap, hoverTooltip, EditorView, ViewPlugin, closeHoverTooltips, hasHoverTooltips } from '@codemirror/view';
	import * as Command from '@getarcaneapp/ui/command';
	import * as ContextMenu from '@getarcaneapp/ui/context-menu';
	import { isTouchDevice } from '@getarcaneapp/ui/hooks/is-touch-device';
	import { mode } from 'mode-watcher';
	import { onMount, untrack } from 'svelte';
	import CodeMirror from 'svelte-codemirror-editor';
	import { toast } from 'svelte-sonner';

	import { m } from '#lib/paraglide/messages.js';
	import userStore from '#lib/stores/user-store.svelte.js';

	import type { YamlPositionContext } from './analysis/compose-analysis';
	import type { ComposeSchemaContext } from './analysis/compose-schema';
	import { analyzeEnvContent } from './analysis/env-analysis';
	import { quadletCompletions, quadletHover } from './analysis/quadlet';
	import type { DiagnosticSummary, EditorContext, OutlineItem } from './analysis/types';
	import { ENV_SNIPPETS, YAML_SNIPPETS } from './editor-constants';
	import { createEnterIndentKeymap } from './enter-indentation';
	import { focusScrollGuard } from './focus-scroll-guard';
	import { createMergeHostAttachment, type MergeAttachmentParams } from './merge-editor.svelte.js';
	import { createDefaultSummary, getEditorStatusHost, hasEditorStatusHost } from './status-context';
	import { createArcaneTheme } from './theme';

	type ComposeAnalysisModule = typeof import('./analysis/compose-analysis');
	type ComposeSchemaModule = typeof import('./analysis/compose-schema');

	let composeAnalysisModulePromise: Promise<ComposeAnalysisModule> | null = null;
	let composeSchemaModulePromise: Promise<ComposeSchemaModule> | null = null;

	function loadComposeAnalysisModule(): Promise<ComposeAnalysisModule> {
		composeAnalysisModulePromise ??= import('./analysis/compose-analysis');
		return composeAnalysisModulePromise;
	}

	function loadComposeSchemaModule(): Promise<ComposeSchemaModule> {
		composeSchemaModulePromise ??= import('./analysis/compose-schema');
		return composeSchemaModulePromise;
	}

	let {
		value = $bindable(''),
		language = 'yaml' as CodeLanguage,
		validationMode,
		placeholder = '',
		readOnly = false,
		fontSize = '12px',
		autoHeight = false,
		hasErrors = $bindable(false),
		fileId,
		originalValue,
		enableDiff = false,
		editorContext = {} as EditorContext,
		validationReady = $bindable(false),
		diagnosticSummary = $bindable(createDefaultSummary()),
		outlineOpen = $bindable(false),
		diffOpen = $bindable(false),
		commandPaletteOpen = $bindable(false),
		statusBar = true,
		'aria-label': ariaLabel,
		'aria-describedby': ariaDescribedby
	}: {
		value?: string;
		language?: CodeLanguage;
		validationMode?: CodeValidationMode;
		placeholder?: string;
		readOnly?: boolean;
		fontSize?: string;
		autoHeight?: boolean;
		hasErrors?: boolean;
		fileId?: string;
		originalValue?: string;
		enableDiff?: boolean;
		editorContext?: EditorContext;
		validationReady?: boolean;
		diagnosticSummary?: DiagnosticSummary;
		outlineOpen?: boolean;
		diffOpen?: boolean;
		commandPaletteOpen?: boolean;
		statusBar?: boolean;
		'aria-label'?: string;
		'aria-describedby'?: string;
	} = $props();
	void hasErrors;

	const statusHost = hasEditorStatusHost() ? getEditorStatusHost() : null;

	let activeOutlineItems = $state.raw<OutlineItem[]>([]);
	let activeView = $state.raw<EditorView | null>(null);
	let schemaState = $state.raw<ComposeSchemaContext | null>(null);
	let shortcutsEnabled = $derived(userStore.current?.preferences?.keyboardShortcutsEnabled !== false);
	const tabWidth = $derived(userStore.current?.preferences?.editorTabWidth ?? 2);
	let schemaHoverSuppressedUntil = 0;

	const schemaHoverSelectionSuppressionMs = 2500;

	const storageKey = $derived(fileId ? `arcane.editor.state:${fileId}` : null);
	const isDiffActive = $derived(Boolean(enableDiff && diffOpen && originalValue !== undefined));
	const effectiveValidationMode = $derived(validationMode ?? languageValidation[language]);
	const effectiveEditorContext = $derived({
		envContent: editorContext?.envContent ?? '',
		composeContents: editorContext?.composeContents ?? [],
		globalVariables: editorContext?.globalVariables ?? {}
	});

	const mergeAttachmentParams = $derived({
		diffActive: isDiffActive,
		readOnly,
		language,
		label: ariaLabel,
		value,
		baseline: originalValue ?? ''
	} satisfies MergeAttachmentParams);

	function updateSummary(patch: Partial<DiagnosticSummary>) {
		let changed = false;
		for (const key in patch) {
			if (diagnosticSummary[key as keyof DiagnosticSummary] !== patch[key as keyof DiagnosticSummary]) {
				changed = true;
				break;
			}
		}
		if (!changed) return;

		diagnosticSummary = {
			...createDefaultSummary(),
			...diagnosticSummary,
			...patch
		};
	}

	function updateSummaryFromDiagnostics(diagnostics: Diagnostic[], patch: Partial<DiagnosticSummary> = {}) {
		let errors = 0;
		let warnings = 0;
		let infos = 0;
		let hints = 0;

		for (const diagnostic of diagnostics) {
			switch (diagnostic.severity) {
				case 'error':
					errors += 1;
					break;
				case 'warning':
					warnings += 1;
					break;
				case 'info':
					infos += 1;
					break;
				case 'hint':
					hints += 1;
					break;
			}
		}

		hasErrors = errors > 0;
		validationReady = true;
		updateSummary({
			errors,
			warnings,
			infos,
			hints,
			validationReady: true,
			...patch
		});
	}

	function markReadOnlyReady() {
		if (!readOnly) return;
		hasErrors = false;
		validationReady = true;
		updateSummary({
			errors: 0,
			warnings: 0,
			infos: 0,
			hints: 0,
			validationReady: true
		});
	}

	function markValidationNotRequiredReady() {
		if (!readOnly && effectiveValidationMode !== 'none') return;
		hasErrors = false;
		validationReady = true;
		activeOutlineItems = [];
		updateSummary({
			errors: 0,
			warnings: 0,
			infos: 0,
			hints: 0,
			validationReady: true
		});
	}

	function updateCursorSummary(view: EditorView) {
		const position = view.state.selection.main.head;
		const line = view.state.doc.lineAt(position);
		updateSummary({
			cursorLine: line.number,
			cursorCol: position - line.from + 1
		});
	}

	function hasNonEmptySelection(view: EditorView): boolean {
		return view.state.selection.ranges.some((range) => !range.empty);
	}

	function isNodeInEditor(view: EditorView, node: Node | null): boolean {
		return !!node && (node === view.dom || view.dom.contains(node));
	}

	function nativeSelectionTouchesEditor(view: EditorView): boolean {
		const selection = view.dom.ownerDocument.getSelection();
		if (!selection || selection.isCollapsed) return false;
		return isNodeInEditor(view, selection.anchorNode) || isNodeInEditor(view, selection.focusNode);
	}

	function suppressSchemaHoverForSelection() {
		schemaHoverSuppressedUntil = performance.now() + schemaHoverSelectionSuppressionMs;
	}

	function isSchemaHoverSuppressed(view: EditorView): boolean {
		return (
			hasNonEmptySelection(view) || nativeSelectionTouchesEditor(view) || performance.now() < schemaHoverSuppressedUntil
		);
	}

	function closeActiveSchemaHoverForSelection(view: EditorView) {
		suppressSchemaHoverForSelection();
		if (hasHoverTooltips(view.state)) {
			view.dispatch({ effects: closeHoverTooltips });
		}
	}

	function persistEditorState(view: EditorView) {
		if (!storageKey) return;
		try {
			const payload = {
				head: view.state.selection.main.head,
				scrollTop: view.scrollDOM.scrollTop
			};
			sessionStorage.setItem(storageKey, JSON.stringify(payload));
		} catch {
			// ignore persistence errors
		}
	}

	function restoreEditorState(view: EditorView) {
		if (!storageKey) return;
		try {
			const raw = sessionStorage.getItem(storageKey);
			if (!raw) return;
			const payload = JSON.parse(raw) as { head?: number; scrollTop?: number };
			if (typeof payload.head === 'number') {
				const bounded = Math.max(0, Math.min(payload.head, view.state.doc.length));
				view.dispatch({ selection: { anchor: bounded } });
			}
			if (typeof payload.scrollTop === 'number') {
				requestAnimationFrame(() => {
					view.scrollDOM.scrollTop = payload.scrollTop ?? 0;
				});
			}
		} catch {
			// ignore bad state payload
		}
	}

	function jumpToOutlineItem(item: OutlineItem) {
		if (!activeView) return;
		activeView.dispatch({
			selection: { anchor: item.from },
			scrollIntoView: true
		});
		activeView.focus();
	}

	function formatEnvContent(content: string): string {
		const lines = content.replaceAll('\r\n', '\n').split('\n');
		const formatted: string[] = [];
		for (const line of lines) {
			const trimmed = line.trim();
			if (!trimmed || trimmed.startsWith('#')) {
				formatted.push(trimmed);
				continue;
			}
			const valueLine = trimmed.startsWith('export ') ? trimmed.slice(7).trim() : trimmed;
			const separator = valueLine.indexOf('=');
			if (separator < 0) {
				formatted.push(trimmed);
				continue;
			}
			const key = valueLine.slice(0, separator).trim().toUpperCase().split(' ').filter(Boolean).join('_');
			const valuePart = valueLine.slice(separator + 1).trim();
			formatted.push(`${key}=${valuePart}`);
		}
		return formatted.filter((line, index) => line !== '' || formatted[index - 1] !== '').join('\n');
	}

	async function formatDocument() {
		if (!activeView || readOnly) return;
		const current = activeView.state.doc.toString();
		let formatted = current;

		if (language === 'yaml') {
			const { parseDocument } = await import('yaml');
			const parsed = parseDocument(current, { strict: false, uniqueKeys: false });
			if (parsed.errors.length === 0) {
				formatted = parsed.toString({ indent: tabWidth, lineWidth: 0 });
			}
		} else if (language === 'env') {
			formatted = formatEnvContent(current);
		}

		if (formatted === current) return;

		activeView.dispatch({
			changes: { from: 0, to: activeView.state.doc.length, insert: formatted }
		});
	}

	function goToLine() {
		if (!activeView) return;
		const raw = window.prompt(m.go_to_line(), String(diagnosticSummary.cursorLine));
		if (!raw) return;
		const lineNumber = Number.parseInt(raw, 10);
		if (Number.isNaN(lineNumber)) return;
		const line = activeView.state.doc.line(Math.max(1, Math.min(lineNumber, activeView.state.doc.lines)));
		activeView.dispatch({
			selection: { anchor: line.from },
			scrollIntoView: true
		});
		activeView.focus();
	}

	function executeCommand(id: string) {
		commandPaletteOpen = false;
		switch (id) {
			case 'format':
				void formatDocument();
				break;
			case 'next-diagnostic':
				if (activeView) nextDiagnostic(activeView);
				break;
			case 'prev-diagnostic':
				if (activeView) previousDiagnostic(activeView);
				break;
			case 'toggle-outline':
				outlineOpen = !outlineOpen;
				break;
			case 'toggle-diff':
				if (enableDiff && originalValue !== undefined) {
					diffOpen = !diffOpen;
				}
				break;
			case 'fold-all':
				if (activeView) foldAll(activeView);
				break;
			case 'unfold-all':
				if (activeView) unfoldAll(activeView);
				break;
			case 'jump-line':
				goToLine();
				break;
		}
	}

	async function copySelection(cut: boolean) {
		if (!activeView) return;
		const view = activeView;
		const { from, to } = view.state.selection.main;
		if (from === to) return;
		try {
			await navigator.clipboard.writeText(view.state.sliceDoc(from, to));
		} catch (error) {
			toast.error(m.common_copy_failed(), { description: error instanceof Error ? error.message : undefined });
			return;
		}
		if (cut && !readOnly) view.dispatch({ changes: { from, to, insert: '' } });
		view.focus();
	}

	async function pasteClipboard() {
		if (!activeView || readOnly) return;
		const view = activeView;
		try {
			const text = await navigator.clipboard.readText();
			view.dispatch(view.state.replaceSelection(text));
		} catch (error) {
			toast.error(m.failed_to_paste(), { description: error instanceof Error ? error.message : undefined });
			return;
		}
		view.focus();
	}

	function selectAllContent() {
		if (!activeView) return;
		activeView.dispatch({ selection: { anchor: 0, head: activeView.state.doc.length } });
		activeView.focus();
	}

	const commandItems = $derived.by(() => {
		const items = [
			{ id: 'format', label: m.format_document(), shortcut: 'Shift+Alt+F' },
			{ id: 'next-diagnostic', label: m.next_diagnostic(), shortcut: 'F8' },
			{ id: 'prev-diagnostic', label: m.previous_diagnostic(), shortcut: 'Shift+F8' },
			{ id: 'toggle-outline', label: outlineOpen ? m.hide_outline() : m.show_outline() },
			{ id: 'fold-all', label: m.fold_all() },
			{ id: 'unfold-all', label: m.unfold_all() },
			{ id: 'jump-line', label: m.jump_to_line() }
		];

		if (enableDiff && originalValue !== undefined) {
			items.splice(4, 0, { id: 'toggle-diff', label: diffOpen ? m.hide_diff() : m.show_diff() });
		}

		return items;
	});

	const schemaCompletions = async (
		context: CompletionContext,
		yamlContext: YamlPositionContext
	): Promise<Completion[]> => {
		const schemaModule = await loadComposeSchemaModule();
		const schema = await schemaModule.getComposeSchemaContext();
		schemaState = schema;
		updateSummary({
			schemaStatus: schema.status,
			schemaMessage: schema.message
		});

		if (!schema.schema) return [];
		const before = context.matchBefore(/[\w.-]*/);
		const prefix = before?.text ?? '';

		if (yamlContext.atKey) {
			return [
				...YAML_SNIPPETS,
				...schemaModule.getCompletionOptionsForPath(schema.schema, yamlContext.parentPath, prefix)
			];
		}

		return schemaModule.getEnumValueCompletions(schema.schema, yamlContext.path);
	};

	const composeCompletionSource = async (context: CompletionContext) => {
		if (language !== 'yaml' || effectiveValidationMode !== 'compose' || readOnly) return null;
		const analysisModule = await loadComposeAnalysisModule();
		const yamlContext = analysisModule.findYamlPositionContext(context.state.doc, context.pos);
		if (!yamlContext) return null;

		const before = context.matchBefore(/[\w.-]*/);
		if (!context.explicit && (!before || before.from === before.to)) return null;

		const options = await schemaCompletions(context, yamlContext);
		if (options.length === 0) return null;

		return {
			from: before ? before.from : context.pos,
			options,
			validFor: /[\w.-]*/
		};
	};

	const envCompletionSource = async (context: CompletionContext) => {
		if (language !== 'env' || effectiveValidationMode !== 'env' || readOnly) return null;
		const before = context.matchBefore(/[A-Za-z0-9_.-]*/);
		if (!context.explicit && (!before || before.from === before.to)) return null;

		const variableOptions = Array.from(
			new Set<string>([
				...Object.keys(effectiveEditorContext.globalVariables),
				...(effectiveEditorContext.envContent ?? '')
					.split('\n')
					.map((line) => line.trim())
					.filter(Boolean)
					.map((line) => line.split('=')[0]?.trim() ?? '')
					.filter(Boolean)
			])
		)
			.sort((a, b) => a.localeCompare(b))
			.map(
				(key) =>
					({
						label: key,
						type: 'variable',
						apply: `${key}=`
					}) satisfies Completion
			);

		return {
			from: before ? before.from : context.pos,
			options: [...ENV_SNIPPETS, ...variableOptions],
			validFor: /[A-Za-z0-9_.-]*/
		};
	};

	const yamlHover = hoverTooltip(
		async (view, position) => {
			if (language !== 'yaml' || effectiveValidationMode !== 'compose' || isSchemaHoverSuppressed(view)) return null;
			const text = view.state.doc;
			const analysisModule = await loadComposeAnalysisModule();
			const variableRef = analysisModule.resolveVariableSourceAtPosition(text, position, effectiveEditorContext);
			if (variableRef) {
				return {
					pos: position,
					create() {
						const dom = document.createElement('div');
						dom.className = 'arcane-hover';
						dom.innerHTML = `<strong>${variableRef.name}</strong><div>${m.podman_pod_mount_source()}: ${variableRef.source}</div>`;
						return { dom };
					}
				};
			}

			const yamlContext = analysisModule.findYamlPositionContext(text, position);
			if (!yamlContext || !yamlContext.currentKey) return null;

			const schemaModule = await loadComposeSchemaModule();
			const schema = schemaState ?? (await schemaModule.getComposeSchemaContext());
			if (isSchemaHoverSuppressed(view)) return null;
			schemaState = schema;
			if (!schema.schema) return null;

			const doc = schemaModule.getSchemaDocForPath(schema.schema, yamlContext.path);
			if (!doc) return null;

			return {
				pos: yamlContext.keyFrom ?? position,
				end: yamlContext.keyTo ?? position,
				create() {
					const dom = document.createElement('div');
					dom.className = 'arcane-hover';
					let examples = '';
					if (doc.examples && doc.examples.length > 0) {
						examples = `<div><strong>${m.examples()}:</strong> ${doc.examples.join(', ')}</div>`;
					}
					dom.innerHTML = `
						<div><strong>${doc.title ?? yamlContext.currentKey}</strong></div>
						${doc.description ? `<div>${doc.description}</div>` : ''}
						${doc.defaultValue ? `<div><strong>${m.common_default()}:</strong> ${doc.defaultValue}</div>` : ''}
						${examples}
					`;
					return { dom };
				}
			};
		},
		{
			hideOn(tr) {
				return tr.selection ? tr.newSelection.ranges.some((range) => !range.empty) : false;
			}
		}
	);

	const selectionHoverGuardExtension: Extension = [
		ViewPlugin.fromClass(
			class {
				private readonly view: EditorView;
				private readonly ownerDocument: Document;

				constructor(view: EditorView) {
					this.view = view;
					this.ownerDocument = view.dom.ownerDocument;
					this.ownerDocument.addEventListener('selectionchange', this.handleSelectionChange);
				}

				update() {
					if (hasNonEmptySelection(this.view)) {
						suppressSchemaHoverForSelection();
					}
				}

				destroy() {
					this.ownerDocument.removeEventListener('selectionchange', this.handleSelectionChange);
				}

				private handleSelectionChange = () => {
					if (nativeSelectionTouchesEditor(this.view)) {
						closeActiveSchemaHoverForSelection(this.view);
					}
				};
			}
		),
		EditorView.domEventHandlers({
			pointerdown(event, view) {
				if (event.pointerType === 'touch' || event.pointerType === 'pen') {
					closeActiveSchemaHoverForSelection(view);
				}
				return false;
			},
			touchstart(_event, view) {
				closeActiveSchemaHoverForSelection(view);
				return false;
			},
			touchmove(_event, view) {
				closeActiveSchemaHoverForSelection(view);
				return false;
			}
		})
	];

	const editorLifecycleExtension = EditorView.updateListener.of((update) => {
		if (!update.view) return;
		if (activeView !== update.view) {
			activeView = update.view;
		}
		if (update.docChanged || update.selectionSet) {
			updateCursorSummary(update.view);
			persistEditorState(update.view);
		}
	});

	const shortcutKeymapExtension = keymap.of([
		...foldKeymap,
		{
			key: 'F8',
			run(view) {
				return nextDiagnostic(view);
			}
		},
		{
			key: 'Shift-F8',
			run(view) {
				return previousDiagnostic(view);
			}
		},
		{
			key: 'Shift-Alt-f',
			run() {
				void formatDocument();
				return true;
			}
		},
		{
			key: 'Mod-Shift-p',
			run() {
				if (!shortcutsEnabled) return false;
				commandPaletteOpen = true;
				return true;
			}
		}
	]);

	const yamlLinter: LintSource = async (view): Promise<Diagnostic[]> => {
		if (readOnly || effectiveValidationMode !== 'compose') {
			validationReady = true;
			hasErrors = false;
			return [];
		}

		const [schemaModule, analysisModule] = await Promise.all([loadComposeSchemaModule(), loadComposeAnalysisModule()]);
		const schema = await schemaModule.getComposeSchemaContext();
		schemaState = schema;
		const analysis = await analysisModule.analyzeComposeContent(view, schema, effectiveEditorContext);
		activeOutlineItems = analysis.outlineItems;

		updateSummaryFromDiagnostics(analysis.diagnostics, {
			schemaStatus: schema.status,
			schemaMessage: schema.message,
			...analysis.summaryPatch
		});

		return analysis.diagnostics;
	};

	const envLinter: LintSource = async (view): Promise<Diagnostic[]> => {
		if (readOnly || effectiveValidationMode !== 'env') {
			validationReady = true;
			hasErrors = false;
			return [];
		}

		const analysis = analyzeEnvContent(view.state.doc.toString(), effectiveEditorContext);
		activeOutlineItems = analysis.outlineItems;

		updateSummaryFromDiagnostics(analysis.diagnostics, {
			schemaStatus: schemaState?.status ?? 'unavailable',
			schemaMessage: schemaState?.message,
			...analysis.summaryPatch
		});

		return analysis.diagnostics;
	};

	const enterIndentKeymaps: Record<CodeLanguage, Extension> = {
		yaml: createEnterIndentKeymap('yaml'),
		env: createEnterIndentKeymap('env'),
		json: createEnterIndentKeymap('json'),
		ini: createEnterIndentKeymap('ini'),
		toml: createEnterIndentKeymap('toml'),
		dockerfile: createEnterIndentKeymap('dockerfile'),
		shell: createEnterIndentKeymap('shell'),
		javascript: createEnterIndentKeymap('javascript'),
		typescript: createEnterIndentKeymap('typescript'),
		markdown: createEnterIndentKeymap('markdown'),
		html: createEnterIndentKeymap('html'),
		systemd: createEnterIndentKeymap('systemd'),
		plaintext: createEnterIndentKeymap('plaintext')
	};

	const activeLanguageExtensions = $derived(loadedLanguageExtensions.get(language) ?? []);

	$effect(() => {
		const lang = language;
		if (untrack(() => loadedLanguageExtensions.has(lang))) return;
		let cancelled = false;
		void loadLanguageExtension(lang).catch((error: unknown) => {
			if (!cancelled) {
				toast.error(m.failed_to_load_syntax_highlighting(), {
					description: error instanceof Error ? error.message : undefined
				});
			}
		});
		return () => {
			cancelled = true;
		};
	});

	function getLanguageExtension(
		lang: CodeLanguage,
		options: { lightweight?: boolean; languageExtensions?: Extension[] } = {}
	): Extension[] {
		const lightweight = options.lightweight === true;
		const extensions: Extension[] = [
			editorLifecycleExtension,
			selectionHoverGuardExtension,
			shortcutKeymapExtension,
			focusScrollGuard
		];

		if (!readOnly) {
			extensions.push(Prec.highest(keymap.of([{ key: 'Tab', run: acceptCompletion }])), enterIndentKeymaps[lang]);
		}

		extensions.push(...(options.languageExtensions ?? activeLanguageExtensions));
		// Popups cover the small editing area on touch devices.
		const completionOptions = { activateOnTyping: !isTouchDevice.current, interactionDelay: 0 };
		switch (lang) {
			case 'yaml':
				if (!readOnly && !lightweight && effectiveValidationMode === 'compose') {
					extensions.push(
						lintGutter(),
						linter(yamlLinter, { delay: 140 }),
						autocompletion({
							...completionOptions,
							override: [composeCompletionSource]
						})
					);
					if (completionOptions.activateOnTyping) {
						extensions.push(yamlHover);
					}
				}
				break;
			case 'systemd':
				if (!readOnly && !lightweight && effectiveValidationMode === 'quadlet') {
					extensions.push(
						lintGutter(),
						linter(
							() => {
								const analysis = editorContext.quadlet?.analysis;
								if (!analysis) return [];
								activeOutlineItems = analysis.outlineItems;
								updateSummaryFromDiagnostics(analysis.diagnostics, analysis.summaryPatch);
								return analysis.diagnostics;
							},
							{ delay: 140 }
						),
						autocompletion({
							...completionOptions,
							override: [
								(context) => (editorContext.quadlet ? quadletCompletions(context, editorContext.quadlet) : null)
							]
						})
					);
					if (completionOptions.activateOnTyping)
						extensions.push(quadletHover(() => editorContext.quadlet, isSchemaHoverSuppressed));
				}
				break;
			case 'env':
				if (!readOnly && !lightweight && effectiveValidationMode === 'env') {
					extensions.push(
						lintGutter(),
						linter(envLinter, { delay: 140 }),
						autocompletion({
							...completionOptions,
							override: [envCompletionSource]
						})
					);
				}
				break;
		}

		return extensions;
	}

	const theme = $derived(createArcaneTheme(mode.current === 'dark'));

	const mergeHostAttachment = createMergeHostAttachment(
		{
			getTheme: () => theme,
			getLanguageExtension,
			loadLanguageExtension,
			onValueChange: (nextValue) => {
				value = nextValue;
			},
			onPrimaryViewReady: (view) => {
				activeView = view;
				restoreEditorState(view);
				updateCursorSummary(view);
				markReadOnlyReady();
				markValidationNotRequiredReady();
			},
			onLoadError: (error) => {
				diffOpen = false;
				toast.error(m.failed_to_load_diff_view(), {
					description: error instanceof Error ? error.message : undefined
				});
			}
		},
		() => mergeAttachmentParams
	);

	const extensions = $derived([
		...getLanguageExtension(language),
		theme,
		indentUnit.of(' '.repeat(tabWidth)),
		EditorState.tabSize.of(tabWidth),
		EditorView.contentAttributes.of({
			...(ariaLabel && { 'aria-label': ariaLabel }),
			...(ariaDescribedby && { 'aria-describedby': ariaDescribedby })
		})
	]);

	const styles = $derived({
		'&': {
			fontSize,
			height: autoHeight ? 'auto' : '100%'
		},
		'.cm-scroller': {
			overflow: autoHeight ? 'visible' : 'auto',
			maxHeight: autoHeight ? 'none' : '100%'
		},
		'&.cm-editor[contenteditable=false]': {
			cursor: 'not-allowed'
		},
		'.cm-content[contenteditable=false]': {
			cursor: 'not-allowed'
		}
	});

	function getEditorTriggerProps(props: Record<string, unknown>): Record<string, unknown> {
		// Drop bits-ui's touch long-press handlers so mobile text selection and native callouts are not obstructed.
		const {
			onpointerdown: _onpointerdown,
			onpointermove: _onpointermove,
			onpointercancel: _onpointercancel,
			onpointerup: _onpointerup,
			oncontextmenu,
			...rest
		} = props;

		return {
			...rest,
			oncontextmenu: (event: MouseEvent) => {
				const pointerType = 'pointerType' in event && typeof event.pointerType === 'string' ? event.pointerType : null;
				if (pointerType === 'touch' || pointerType === 'pen') {
					return;
				}
				if (pointerType === null && event.button !== 2 && isTouchDevice.current) {
					return;
				}
				if (typeof oncontextmenu === 'function') {
					oncontextmenu(event);
				}
			}
		};
	}

	function wireNormalView(view: EditorView) {
		if (!isDiffActive) {
			activeView = view;
			restoreEditorState(view);
			updateCursorSummary(view);
			markReadOnlyReady();
			markValidationNotRequiredReady();
		}
	}

	const diagnosticCount = $derived(
		diagnosticSummary.errors + diagnosticSummary.warnings + diagnosticSummary.infos + diagnosticSummary.hints
	);

	onMount(() => {
		if (!statusHost) return;
		const readStatus = () => ({
			...diagnosticSummary,
			diagnostics: diagnosticCount,
			validating: !validationReady
		});
		statusHost.current = readStatus;
		return () => {
			if (statusHost.current === readStatus) statusHost.current = null;
		};
	});
</script>

<div class={['arcane-code-editor', autoHeight ? 'auto-height' : 'full-height']}>
	<ContextMenu.Root>
		<ContextMenu.Trigger>
			{#snippet child({ props })}
				<div {...getEditorTriggerProps(props)} class="editor-main">
					{#if isDiffActive}
						<div class="merge-shell">
							<div class="merge-pane-header">
								<div class="merge-pane-label merge-pane-label-new">
									{readOnly ? m.selected_version() : m.new_editable()}
								</div>
								<div class="merge-pane-label merge-pane-label-old">{m.original_read_only()}</div>
							</div>
							<div class="merge-legend">
								<span class="merge-badge merge-badge-add">+ {m.added()}</span>
								<span class="merge-badge merge-badge-del">- {m.removed()}</span>
							</div>
							<div class="merge-host" {@attach mergeHostAttachment}></div>
						</div>
					{:else}
						<CodeMirror
							bind:value
							{extensions}
							{styles}
							{placeholder}
							readonly={readOnly}
							nodebounce={true}
							onready={wireNormalView}
						/>
					{/if}

					{#if outlineOpen && activeOutlineItems.length > 0}
						<div
							class="absolute top-2 right-2 z-(--arcane-z-sticky) max-h-full-inset w-64 overflow-hidden rounded-sm border bg-popover text-popover-foreground shadow-lg"
						>
							<div class="border-b px-3 py-2 text-xs font-bold">{m.outline()}</div>
							<div class="max-h-80 overflow-auto p-1">
								{#each activeOutlineItems as item (item.id)}
									<button
										type="button"
										class={[
											'w-full rounded-sm px-2 py-1 text-left text-xs hover:bg-primary/18',
											item.level === 1 && 'pl-4'
										]}
										onclick={() => jumpToOutlineItem(item)}
									>
										{item.label}
									</button>
								{/each}
							</div>
						</div>
					{/if}
				</div>
			{/snippet}
		</ContextMenu.Trigger>
		<ContextMenu.Content class="min-w-56 whitespace-nowrap">
			<ContextMenu.Item disabled={readOnly} onSelect={() => void copySelection(true)}>{m.cut()}</ContextMenu.Item>
			<ContextMenu.Item onSelect={() => void copySelection(false)}>{m.common_copy()}</ContextMenu.Item>
			<ContextMenu.Item disabled={readOnly} onSelect={() => void pasteClipboard()}>{m.paste()}</ContextMenu.Item>
			<ContextMenu.Item onSelect={selectAllContent}>{m.common_select_all()}</ContextMenu.Item>
			<ContextMenu.Separator />
			{#each commandItems as item (item.id)}
				<ContextMenu.Item onSelect={() => executeCommand(item.id)}>
					<span class="flex-1">{item.label}</span>
					{#if item.shortcut}
						<ContextMenu.Shortcut class="ml-6">{item.shortcut}</ContextMenu.Shortcut>
					{/if}
				</ContextMenu.Item>
			{/each}
			<ContextMenu.Separator />
			<ContextMenu.Item onSelect={() => (commandPaletteOpen = true)}>
				{m.compose_editor_command_palette()}
			</ContextMenu.Item>
		</ContextMenu.Content>
	</ContextMenu.Root>

	{#if statusBar && !statusHost}
		<div class="editor-status">
			<span>{diagnosticSummary.errors} {diagnosticSummary.errors === 1 ? m.common_error() : m.editor_errors()}</span>
			<span>{diagnosticSummary.warnings} {diagnosticSummary.warnings === 1 ? m.warning() : m.editor_warnings()}</span>
			<span>{m.editor_schema()}: {diagnosticSummary.schemaStatus}</span>
			<span>{m.editor_line()} {diagnosticSummary.cursorLine}, {m.editor_column()} {diagnosticSummary.cursorCol}</span>
			<span>{m.diagnostics()}: {diagnosticCount}</span>
			{#if !validationReady}
				<span class="status-muted">{m.editor_validating()}</span>
			{/if}
		</div>
	{/if}

	<Command.Dialog bind:open={commandPaletteOpen} title={m.editor_commands()} description={m.editor_commands_desc()}>
		<Command.Input placeholder={m.editor_search_commands()} />
		<Command.List>
			<Command.Empty>{m.common_no_results_found()}</Command.Empty>
			<Command.Group>
				{#each commandItems as item (item.id)}
					<Command.Item value={item.label} onSelect={() => executeCommand(item.id)}>
						<span class="flex-1">{item.label}</span>
						{#if item.shortcut}
							<Command.Shortcut>{item.shortcut}</Command.Shortcut>
						{/if}
					</Command.Item>
				{/each}
			</Command.Group>
		</Command.List>
	</Command.Dialog>
</div>

<style>
	:global(.arcane-code-editor.full-height) {
		height: 100%;
		display: flex;
		flex-direction: column;
		min-height: 0;
	}
	:global(.arcane-code-editor.auto-height) {
		height: auto;
		display: flex;
		flex-direction: column;
	}
	.editor-main {
		position: relative;
		flex: 1;
		min-height: 0;
	}
	:global(.arcane-code-editor.full-height .codemirror-wrapper) {
		height: 100%;
	}
	:global(.arcane-code-editor.full-height .cm-editor) {
		height: 100%;
	}
	:global(.arcane-code-editor.auto-height .codemirror-wrapper) {
		height: auto;
	}
	:global(.arcane-code-editor.auto-height .cm-editor) {
		height: auto;
		min-height: 120px;
	}
	:global(.arcane-code-editor.auto-height .cm-editor .cm-scroller) {
		flex: 1 1 auto;
		overflow-y: visible;
	}
	:global(.arcane-code-editor.auto-height .cm-editor .cm-gutters) {
		align-self: stretch;
		height: auto;
	}
	:global(.arcane-code-editor .cm-editor .cm-scroller) {
		overflow-x: auto;
	}
	:global(.arcane-code-editor .cm-editor .cm-gutters) {
		border-right: none;
	}
	:global(.arcane-code-editor .cm-editor:has(.cm-placeholder) .cm-activeLine),
	:global(.arcane-code-editor .cm-editor:has(.cm-placeholder) .cm-activeLineGutter) {
		background-color: transparent;
	}
	:global(.arcane-code-editor .cm-mergeView) {
		height: 100%;
	}
	.merge-shell {
		height: 100%;
		min-height: 0;
		display: flex;
		flex-direction: column;
		background: var(--code-editor-background, color-mix(in oklab, var(--background) 96%, black 4%));
	}
	.merge-pane-header {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 0.5rem;
		padding: 0.35rem 0.5rem;
		border-bottom: 1px solid var(--border);
	}
	.merge-pane-label {
		font-size: 0.72rem;
		font-weight: 700;
		padding: 0.25rem 0.5rem;
		border-radius: calc(var(--radius) / 2);
		text-align: center;
	}
	.merge-pane-label-new {
		color: var(--success);
		background: color-mix(in oklab, var(--success) 18%, transparent);
		border: 1px solid color-mix(in oklab, var(--success) 45%, transparent);
	}
	.merge-pane-label-old {
		color: var(--destructive);
		background: color-mix(in oklab, var(--destructive) 18%, transparent);
		border: 1px solid color-mix(in oklab, var(--destructive) 45%, transparent);
	}
	.merge-legend {
		display: flex;
		gap: 0.5rem;
		align-items: center;
		padding: 0.3rem 0.5rem;
		border-bottom: 1px solid var(--border);
	}
	.merge-badge {
		font-size: 0.68rem;
		font-weight: 600;
		line-height: 1;
		padding: 0.22rem 0.45rem;
		border-radius: 999px;
		corner-shape: round;
	}
	.merge-badge-add {
		color: var(--success);
		background: color-mix(in oklab, var(--success) 16%, transparent);
		border: 1px solid color-mix(in oklab, var(--success) 40%, transparent);
	}
	.merge-badge-del {
		color: var(--destructive);
		background: color-mix(in oklab, var(--destructive) 16%, transparent);
		border: 1px solid color-mix(in oklab, var(--destructive) 40%, transparent);
	}
	.merge-host {
		flex: 1;
		min-height: 0;
	}
	:global(.arcane-code-editor .merge-host .cm-mergeView) {
		height: 100%;
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}
	:global(.arcane-code-editor .merge-host .cm-mergeViewEditors) {
		height: 100%;
		min-height: 0;
	}
	:global(.arcane-code-editor .merge-host .cm-mergeViewEditor) {
		height: 100%;
		min-height: 0;
		display: flex;
		flex-direction: column;
	}
	:global(.arcane-code-editor .merge-host .cm-mergeViewEditor:first-child) {
		border-right: 1px solid var(--border);
	}
	:global(.arcane-code-editor .merge-host .cm-mergeViewEditor .cm-editor) {
		height: 100% !important;
		min-height: 0;
	}
	:global(.arcane-code-editor .merge-host .cm-mergeViewEditor .cm-scroller) {
		height: 100% !important;
		overflow: auto !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-a .cm-changedLine),
	:global(.arcane-code-editor .merge-host .cm-merge-a .cm-inlineChangedLine) {
		background-color: color-mix(in oklab, var(--success) 14%, transparent) !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-changedLine),
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-inlineChangedLine),
	:global(.arcane-code-editor .merge-host .cm-deletedChunk) {
		background-color: color-mix(in oklab, var(--destructive) 14%, transparent) !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-a .cm-changedText) {
		background: linear-gradient(
				color-mix(in oklab, var(--success) 70%, transparent),
				color-mix(in oklab, var(--success) 70%, transparent)
			)
			bottom/100% 2px no-repeat !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-changedText),
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-deletedText),
	:global(.arcane-code-editor .merge-host .cm-deletedChunk .cm-deletedText) {
		background: linear-gradient(
				color-mix(in oklab, var(--destructive) 75%, transparent),
				color-mix(in oklab, var(--destructive) 75%, transparent)
			)
			bottom/100% 2px no-repeat !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-a .cm-changedLineGutter) {
		background-color: var(--success) !important;
	}
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-changedLineGutter),
	:global(.arcane-code-editor .merge-host .cm-merge-b .cm-deletedLineGutter) {
		background-color: var(--destructive) !important;
	}
	.editor-status {
		display: flex;
		gap: 0.75rem;
		align-items: center;
		padding: 0.25rem 0.5rem;
		font-size: 0.7rem;
		border-top: 1px solid var(--border);
		background: color-mix(in oklab, var(--background) 92%, black 8%);
		overflow-x: auto;
		white-space: nowrap;
	}
	.status-muted {
		opacity: 0.7;
	}
	:global(.arcane-hover) {
		max-width: 26rem;
		padding: 0.5rem 0.625rem;
		font-size: 0.75rem;
		line-height: 1.4;
		pointer-events: none;
		border-radius: calc(var(--radius) / 1.5);
		border: 1px solid var(--border);
		background: color-mix(in oklab, var(--background) 96%, black 4%);
		box-shadow: 0 8px 24px rgba(0, 0, 0, 0.3);
	}
</style>
