<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import {
		buildBinds,
		buildEnv,
		emptyContainerFormRows,
		parseBindString
	} from '#lib/components/containers/container-form/container-form-state.js';
	import KeyValueEditor from '#lib/components/form/key-value-editor.svelte';
	import LabeledSwitch from '#lib/components/form/labeled-switch.svelte';
	import PortMappingEditor from '#lib/components/form/port-mapping-editor.svelte';
	import SelectWithLabel from '#lib/components/form/select-with-label.svelte';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import VolumeMountEditor from '#lib/components/form/volume-mount-editor.svelte';
	import { Label } from '#lib/components/ui/label/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { quadletResourcesQuery } from '#lib/query/podman.js';
	import { portText } from '#lib/utils/port-schema.js';

	let {
		open = $bindable(false),
		rootless,
		environmentId,
		onApply
	}: { open: boolean; rootless: boolean; environmentId: string; onApply: (content: string) => void } = $props();
	const resources = createQuery(() => ({ ...quadletResourcesQuery(environmentId), enabled: open }));
	const templates = [
		{ value: 'custom', label: m.common_custom() },
		{ value: 'web', label: m.web_server() },
		{ value: 'storage', label: m.persistent_storage(), mount: 'web-data:/usr/share/nginx/html' },
		{ value: 'db', label: m.database_server(), mount: 'redis-data:/data' }
	];
	let template = $state('custom');
	let image = $state('');
	let name = $state('');
	let restart = $state('on-failure');
	let boot = $state(true);
	const rows = $state(emptyContainerFormRows());

	function choose(value: string) {
		template = value;
		const mount = templates.find((item) => item.value === value)?.mount;
		rows.volumes = mount ? [parseBindString(mount)] : [];
		if (value === 'custom') {
			image = '';
			rows.ports = [];
			return;
		}
		const db = value === 'db';
		image = db ? 'docker.io/library/redis:alpine' : 'docker.io/library/nginx:alpine';
		rows.ports = [
			{
				hostIp: db ? '127.0.0.1' : '',
				hostPort: db ? '6379' : '8080',
				containerPort: db ? '6379' : '80',
				protocol: 'tcp'
			}
		];
	}
	const setupSchema = z.object({
		image: z
			.string()
			.trim()
			.min(1, { error: () => m.image_is_required() }),
		ports: z.array(z.object({ hostPort: portText(1), containerPort: portText(1).min(1) })),
		volumes: z.array(
			z
				.object({ kind: z.enum(['bind', 'volume', 'mount']), source: z.string(), target: z.string().startsWith('/') })
				.refine((row) => row.source.trim() && (row.kind !== 'volume' || /^[a-zA-Z0-9][\w.-]*$/.test(row.source)))
		),
		env: z.array(z.object({ key: z.string().trim().regex(/^\w+$/) }))
	});
	const validation = $derived(setupSchema.safeParse({ image, ...rows }));
	const hasInvalidRows = $derived(!!validation.error?.issues.some((issue) => issue.path[0] !== 'image'));
	const preview = $derived.by(() => {
		const entries = ['[Container]', `Image=${image.trim()}`];
		if (name.trim()) entries.push(`ContainerName=${name.trim()}`);
		for (const { hostIp, hostPort, containerPort, protocol } of rows.ports) {
			const ip = hostIp.trim();
			const address = ip.includes(':') && !ip.startsWith('[') ? `[${ip}]` : ip;
			const published = hostPort.trim();
			const host = address ? `${address}:${published}:` : published && `${published}:`;
			entries.push(`PublishPort=${host}${containerPort.trim()}/${protocol}`);
		}
		for (const bind of buildBinds(rows)) entries.push(`Volume=${bind}`);
		for (const variable of buildEnv(rows)) entries.push(`Environment=${JSON.stringify(variable)}`);
		entries.push('', '[Service]', `Restart=${restart}`);
		if (boot) entries.push('', '[Install]', `WantedBy=${rootless ? 'default.target' : 'multi-user.target'}`);
		return entries.join('\n') + '\n';
	});
</script>

<ResponsiveDialog
	bind:open
	title={m.guided_setup()}
	description={m.guided_setup_description()}
	contentClass="sm:max-w-5xl"
>
	<div class="grid max-h-120 gap-5 overflow-auto px-1 lg:grid-cols-2">
		<div class="min-w-0 space-y-4">
			<SelectWithLabel
				id="quadlet-template"
				label={m.podman_quadlet_template()}
				value={template}
				options={templates}
				onValueChange={choose}
			/>
			<TextInputWithLabel
				id="quadlet-image"
				label={m.common_image()}
				required
				bind:value={image}
				placeholder="docker.io/library/nginx:alpine"
			/>
			<TextInputWithLabel
				id="quadlet-container-name"
				label={m.container_name_label()}
				bind:value={name}
				placeholder={m.container_name_placeholder()}
			/>
			<div class="space-y-2"><Label>{m.common_port_mappings()}</Label><PortMappingEditor bind:rows={rows.ports} /></div>
			<div class="space-y-2">
				<Label>{m.volume_mounts_title()}</Label><VolumeMountEditor
					bind:rows={rows.volumes}
					volumes={resources.data?.resources.Volume}
					allowNewVolumes
				/>
			</div>
			<div class="space-y-2">
				<Label>{m.common_environment_variables()}</Label><KeyValueEditor bind:rows={rows.env} />
			</div>
			<SelectWithLabel
				id="quadlet-restart"
				label={m.common_restart_policy()}
				bind:value={restart}
				options={[
					{ value: 'no', label: m.common_no() },
					{ value: 'on-failure', label: m.restart_policy_on_failure() },
					{ value: 'always', label: m.common_always() }
				]}
			/>
			<LabeledSwitch id="quadlet-boot" label={m.start_at_boot()} bind:checked={boot} />
		</div>
		<div class="min-w-0 space-y-2 self-start lg:sticky lg:top-0">
			<h3 class="text-sm font-medium">{m.preview()}</h3>
			<pre class="max-h-96 overflow-auto rounded-md bg-muted p-4 font-mono text-xs break-all whitespace-pre-wrap">{
				preview
			}</pre>
			{#if hasInvalidRows}<p role="alert" class="text-sm text-destructive">{m.invalid_setup_line()}</p>{/if}
		</div>
	</div>
	{#snippet footer()}
		<ArcaneButton action="cancel" onclick={() => (open = false)} />
		<ArcaneButton
			action="base"
			customLabel={m.apply()}
			disabled={!validation.success}
			onclick={() => {
				open = false;
				onApply(preview);
			}}
		/>
	{/snippet}
</ResponsiveDialog>
