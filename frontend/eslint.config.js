import { plugin as shadcn } from '@shadcn/lint';
import tsParser from '@typescript-eslint/parser';
import svelteParser from 'svelte-eslint-parser';

import { shadcnRules, uiRules } from './shadcn-lint.ts';

// Oxlint's shadcn plugin sees Svelte scripts but not template classes.
export default [
	{ ignores: ['.svelte-kit/**', 'build/**', 'src/paraglide/**', 'src/lib/paraglide/**'] },
	{
		files: ['**/*.svelte'],
		languageOptions: {
			parser: svelteParser,
			parserOptions: { parser: tsParser }
		},
		plugins: { shadcn },
		settings: {
			shadcn: {
				ui: ['@getarcaneapp/ui', '#lib/components/ui'],
				ignoreImports: ['^@getarcaneapp/ui/arcane-(button|tooltip)$'],
				themeImports: ['^@getarcaneapp/ui/']
			}
		},
		rules: shadcnRules
	},
	{
		files: ['src/lib/components/ui/**/*.svelte'],
		rules: uiRules
	}
];
