import { readdir, rm } from 'node:fs/promises';
import path from 'node:path';

import { paraglideVitePlugin } from '@inlang/paraglide-js';
import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import Icons from 'unplugin-icons/vite';
import { defineConfig, searchForWorkspaceRoot, lazyPlugins, type Plugin } from 'vite-plus';
import { z } from 'zod';

import { shadcnRules, uiRules } from './shadcn-lint';

const backend = process.env['DEV_BACKEND_URL'] || 'http://localhost:3552';
const { protocol, hostname } = new URL(backend);
const localHTTPS = protocol === 'https:' && ['localhost', '127.0.0.1'].includes(hostname);
const insecureTLS = z
	.stringbool({ truthy: ['1', 'true', 'yes', 'on'], falsy: ['0', 'false', 'no', 'off'] })
	.catch(localHTTPS)
	.parse(process.env['DEV_BACKEND_INSECURE_TLS']?.trim());

const activeLocaleMessages: Plugin = {
	name: 'active-locale-messages',
	transform(code, id) {
		const [, file] = id.split('/src/lib/paraglide/messages/');
		if (file === '_index.js') {
			const messages = code.split('\n').flatMap((line) => {
				if (line.startsWith('export {')) return line;
				if (!line.startsWith('const ') && !line.startsWith('export const ')) return [];
				const [declaration = ''] = line.split(' = ');
				return `${declaration} = (inputs) => catalog.${declaration.split(' ').at(-1)}(inputs);`;
			});
			return { code: ["import { catalog } from '#lib/utils/message-catalog.js';", ...messages].join('\n'), map: null };
		}
		if (file) {
			return { code: code.replaceAll(' from "./en.js"', ` from "./en.js?${file}"`), map: null };
		}
	}
};

async function pruneToGzipOnly(dir: string): Promise<void> {
	const entries = await readdir(dir, { withFileTypes: true });
	const fileNames = new Set(entries.filter((entry) => entry.isFile()).map((entry) => entry.name));

	await Promise.all(
		entries.map(async (entry) => {
			const fullPath = path.join(dir, entry.name);
			if (entry.isDirectory()) {
				await pruneToGzipOnly(fullPath);
				return;
			}
			if (!entry.isFile()) return;
			if (entry.name.endsWith('.br') || (!entry.name.endsWith('.gz') && fileNames.has(`${entry.name}.gz`))) {
				await rm(fullPath);
			}
		})
	);
}

const staticPagesDir = process.env['BUILD_PATH'] ?? '../backend/frontend/dist';
const staticAdapter = adapter({
	pages: staticPagesDir,
	fallback: 'index.html',
	precompress: true
});

export default defineConfig({
	lint: {
		overrides: [
			{ files: ['src/**/*.ts'], jsPlugins: ['@shadcn/lint'], rules: shadcnRules },
			{ files: ['src/lib/components/ui/**/*.ts'], rules: uiRules }
		]
	},
	plugins: lazyPlugins(() => [
		tailwindcss(),
		sveltekit({
			preprocess: vitePreprocess(),
			adapter: {
				...staticAdapter,
				async adapt(builder) {
					await staticAdapter.adapt(builder);
					await pruneToGzipOnly(path.resolve(import.meta.dirname, staticPagesDir));
				}
			}
		}),
		paraglideVitePlugin({
			project: './project.inlang',
			outdir: './src/lib/paraglide',
			outputStructure: 'locale-modules',
			cookieName: 'locale',
			strategy: ['cookie', 'preferredLanguage', 'baseLocale']
		}),
		activeLocaleMessages,
		Icons({
			compiler: 'svelte',
			autoInstall: true,
			// Icons are decorative by default; an icon that carries its own label sets aria-hidden={false}.
			iconCustomizer: (_collection, _icon, props) => {
				props['aria-hidden'] = 'true';
			}
		})
	]),
	resolve: {
		alias: {
			entities: `${import.meta.dirname}/src/lib/utils/xml-entities.ts`
		}
	},
	build: {
		target: 'es2022',
		rolldownOptions: {
			checks: {
				pluginTimings: false
			},
			output: {
				codeSplitting: {
					groups: [
						{
							name: 'payload',
							test: '@sveltejs/kit/src/runtime/client/payload.js',
							priority: 2
						},
						{
							name: 'preload',
							test: 'vite/preload-helper',
							priority: 2
						},
						{
							name: 'framework',
							test: /[\\/]node_modules[\\/](?:svelte|devalue|@tanstack[\\/](?:query-core|svelte-query))[\\/]/,
							priority: 1
						},
						{
							// Keep Bits UI and its state primitives together: dialog initialization calls shared helpers at module load.
							name: 'ui-core',
							test: /[\\/]node_modules[\\/](?:bits-ui|runed|svelte-toolbelt)[\\/]/,
							priority: 2
						},
						{
							name: 'ui',
							test: /[\\/]node_modules[\\/](?:tailwind-variants|tailwind-merge|svelte-sonner|@floating-ui|tabbable|mode-watcher|clsx)[\\/]/,
							priority: 1,
							entriesAware: true,
							entriesAwareMergeThreshold: 100000
						},
						{
							name: 'messages',
							test: /[\\/]src[\\/]lib[\\/](?:paraglide[\\/](?:runtime|messages|messages[\\/]_index)|utils[\\/]message-catalog)\.[jt]s$/,
							priority: 2
						},
						{
							name: 'icons',
							test: '~icons/',
							priority: 1,
							entriesAware: true,
							entriesAwareMergeThreshold: 50000
						},
						{
							name: 'yaml',
							test: /[\\/]node_modules[\\/]yaml[\\/]/,
							priority: 1
						},
						{
							name: 'root',
							test: '/src/routes/+layout.'
						},
						{
							name: 'auth',
							test: '/src/routes/(auth)/',
							entriesAware: true,
							entriesAwareMergeThreshold: 20000
						},
						{
							name: 'app',
							test: '/src/routes/(app)/+layout.'
						},
						{
							name: 'common',
							minShareCount: 10,
							entriesAware: true,
							entriesAwareMergeThreshold: 20000
						}
					]
				}
			}
		}
	},
	server: {
		allowedHosts: ['arcane-frontend-dev'],
		fs: {
			allow: [searchForWorkspaceRoot(process.cwd())]
		},
		host: process.env['HOST'],
		proxy: {
			'/api': {
				target: backend,
				changeOrigin: true,
				ws: true,
				secure: !insecureTLS
			}
		}
	}
});
