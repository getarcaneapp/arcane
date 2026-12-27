# @getarcaneapp/ui

The Svelte components and design tokens of [Arcane](https://getarcane.app), for building plugin pages that match the app.

## Installation

```sh
pnpm add -D @getarcaneapp/ui bits-ui tailwindcss @tailwindcss/vite unplugin-icons @iconify-json/solar @iconify-json/simple-icons @iconify-json/svg-spinners
```

Add the Tailwind and icon plugins:

```ts
// vite.config.ts
import tailwindcss from '@tailwindcss/vite';
import Icons from 'unplugin-icons/vite';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit(),
		Icons({
			compiler: 'svelte',
			iconCustomizer: (_collection, _icon, props) => {
				props['aria-hidden'] = 'true';
			}
		})
	]
});
```

Add the icon types:

```json
// tsconfig.json
{
	"extends": "$app/tsconfig",
	"compilerOptions": {
		"types": ["$app/types", "unplugin-icons/types/svelte"]
	}
}
```

Import the styles in the stylesheet your page loads:

```css
@import 'tailwindcss';
@import '@getarcaneapp/ui/styles.css';
```

## Usage

```svelte
<script lang="ts">
	import { ArcaneButton, ButtonTooltip } from '@getarcaneapp/ui/arcane-button';
	import { ContainersIcon } from '@getarcaneapp/ui/icons';
	import * as Table from '@getarcaneapp/ui/table';
	import * as Tooltip from '@getarcaneapp/ui/tooltip';
	import { cn } from '@getarcaneapp/ui/utils';
</script>

<Tooltip.Provider>
	<ButtonTooltip />
	<ArcaneButton action="save" />
	<ArcaneButton action="refresh" size="icon" />
</Tooltip.Provider>
```

Every folder in `src/lib/components` is an import path. Render `ButtonTooltip` once per page to show the names of icon-only buttons.

Inside Arcane, colors, radius and fonts follow the user's theme. Elsewhere, dark mode follows a `dark` class on `<html>`.

## Labels

Built-in text, such as button names, is English. Replace any of it once at startup:

```ts
import { setUiLabels } from '@getarcaneapp/ui/labels';

setUiLabels({ common_save: () => 'Speichern' });
```
