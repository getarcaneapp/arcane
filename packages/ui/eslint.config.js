import frontendConfig from '../../frontend/eslint.config.js';
import { uiRules } from '../../frontend/shadcn-lint.ts';

export default [...frontendConfig, { files: ['src/**/*.svelte'], rules: uiRules }];
