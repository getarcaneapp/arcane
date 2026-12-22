const xmlEntities: Record<string, string> = { '"': '&quot;', '&': '&amp;', "'": '&apos;', '<': '&lt;', '>': '&gt;' };
const escapedCharacters =
	/["&'<>\x80-\uD7FF\uE000-\uFFFF]|[\uD800-\uDBFF][\uDC00-\uDFFF]?|(?:[^\uD800-\uDBFF]|^)[\uDC00-\uDFFF]/g;

export function encodeXML(text: string): string {
	return text.replace(
		escapedCharacters,
		(match) => xmlEntities[match] ?? `&#x${match.codePointAt(0)?.toString(16).toUpperCase()};`
	);
}
