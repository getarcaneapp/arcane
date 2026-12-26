import { asset } from '$app/paths';

import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
import { THEME_TOKENS } from '#lib/types/ui/theme.js';

import styles from './plugin.css?inline';

const tokens = [
	...THEME_TOKENS,
	'radius',
	'destructive',
	'success',
	'warning',
	'info',
	'button-shadow',
	'font-sans',
	'font-mono',
	'font-code',
	'interface-tracking'
];

export function bootstrap(context: {
	pluginId: string;
	environments: EnvironmentRef[];
	target: string;
	containerId?: string;
}) {
	return `<!doctype html><html${context.target === 'dashboard.widget' ? ' class="widget"' : ''}><meta charset="utf-8">
 <style>
 @font-face {font-family:"Mona Sans Display";src:url("${asset('fonts/MonaSansDisplay.woff2')}");font-weight:200 900}
 @font-face {font-family:"Mona Sans Mono";src:url("${asset('fonts/MonaSansMono.woff2')}");font-weight:200 900}
 ${styles}</style>
 <script>
 const arcaneHost = window.frameElement.arcaneHost;
 arcaneHost.syncTheme();
 window.arcane = Object.freeze({
    document: parent.document,
    signal: arcaneHost.signal,
    context: Object.freeze(${JSON.stringify(context).replaceAll('<', '\\u003c')}),
    call: (method, params, {environments} = {}) => arcaneHost.call(method, params, environments),
    api: (operation, {environments, ...options} = {}) => arcaneHost.call('$api', {...options, operation}, environments)
 });
 </script>`;
}

// The document keeps plugin styles local while scripts can extend the app directly.
export function connect(
	frame: HTMLIFrameElement,
	source: string,
	call: (method: string, params?: Record<string, unknown>, environmentIds?: string[]) => Promise<unknown>
) {
	const controller = new AbortController();
	Object.assign(frame, { arcaneHost: { signal: controller.signal, call, syncTheme } });
	const root = document.documentElement;
	function syncTheme() {
		const target = frame.contentDocument?.documentElement;
		if (!target) return;
		const style = getComputedStyle(root);
		target.classList.toggle('dark', root.classList.contains('dark'));
		target.style.colorScheme = style.colorScheme;
		target.style.fontSize = style.fontSize;
		for (const token of tokens) target.style.setProperty('--' + token, style.getPropertyValue('--' + token));
	}
	const observer = new MutationObserver(syncTheme);
	observer.observe(root, { attributes: true, attributeFilter: ['class', 'style', 'data-app-theme', 'lang'] });
	const resize = new ResizeObserver(() => {
		const body = frame.contentDocument?.body;
		if (body) frame.height = String(Math.ceil(body.getBoundingClientRect().height));
	});
	frame.addEventListener(
		'load',
		() => {
			resize.disconnect();
			const body = frame.contentDocument?.body;
			if (body && !frame.hidden) resize.observe(body, { box: 'border-box' });
		},
		{ signal: controller.signal }
	);
	frame.height = '0';
	frame.srcdoc = source;
	return () => {
		controller.abort();
		resize.disconnect();
		observer.disconnect();
	};
}
