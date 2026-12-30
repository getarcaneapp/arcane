import { defineConfig } from 'vite-plus';

// Allow tsrs to load the Svelte content mapper in editor lint runs (CLI: just/lint.just).
process.env.TSRS_LINT_RUN_EXTERNAL_CODE = '1';

export default defineConfig({
	fmt: {
		useTabs: true,
		singleQuote: true,
		trailingComma: 'none',
		printWidth: 120,
		sortPackageJson: { sortScripts: true },
		sortImports: true,
		sortTailwindcss: {
			stylesheet: './frontend/src/routes/layout.css',
			attributes: ['class'],
			functions: ['clsx', 'cn'],
			preserveWhitespace: true
		},
		ignorePatterns: [
			'backend/**',
			'cli/**',
			'types/**',
			'.devcontainer/devcontainer-lock.json',
			'frontend/.svelte-kit/**',
			'frontend/build/**',
			'frontend/messages/**',
			'frontend/src/lib/paraglide/**',
			'packages/types/src/api.d.ts',
			'packages/tests/.report/**'
		]
	},
	staged: {
		'{frontend,packages/types,packages/ui}/**/*': "sh -c 'just format frontend --check'",
		'packages/tests/**/*.{ts,tsx,js,jsx,mts,cts}': "sh -c 'just format tests --check'",
		'{backend,cli,types}/**/*': "sh -c 'just format go --check'"
	},
	test: {
		exclude: ['**/node_modules/**', 'packages/tests/**'],
		passWithNoTests: true
	},
	lint: {
		ignorePatterns: ['backend/resources/scalar/**'],
		jsPlugins: [{ name: 'vite-plus', specifier: 'vite-plus/oxlint-plugin' }],
		rules: { 'vite-plus/prefer-vite-plus-imports': 'error' },
		options: { typeAware: true, typeCheck: true }
	}
});
