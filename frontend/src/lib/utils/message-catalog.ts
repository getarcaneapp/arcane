import type { Locale } from '#lib/paraglide/runtime.js';

const catalogs = import.meta.glob(['../paraglide/messages/*.js', '!../paraglide/messages/_index.js']);

let catalogLocale: Locale | undefined;

export let catalog: unknown;

export async function loadCatalog(locale: Locale) {
	if (locale === catalogLocale) return;
	catalog = await catalogs[`../paraglide/messages/${locale}.js`]!();
	catalogLocale = locale;
}
