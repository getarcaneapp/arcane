import { defineConfig } from 'vite-plus';

import { shadcnRules, uiRules } from '../../frontend/shadcn-lint';

export default defineConfig({
	lint: {
		overrides: [{ files: ['src/**/*.ts'], jsPlugins: ['@shadcn/lint'], rules: { ...shadcnRules, ...uiRules } }]
	}
});
