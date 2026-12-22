import { createContext, type Snippet } from 'svelte';

import type { DiagnosticSummary } from './analysis/types';

export type EditorStatus = DiagnosticSummary & {
	diagnostics: number;
	validating: boolean;
};

export type EditorStatusHost = {
	current: (() => EditorStatus) | null;
	actions: Snippet | null;
};

export const [getEditorStatusHost, setEditorStatusHost, hasEditorStatusHost] = createContext<EditorStatusHost>();

export function createDefaultSummary(): DiagnosticSummary {
	return {
		errors: 0,
		warnings: 0,
		infos: 0,
		hints: 0,
		schemaStatus: 'unavailable',
		schemaMessage: undefined,
		cursorLine: 1,
		cursorCol: 1,
		validationReady: false
	};
}
