<script module lang="ts">
	export type PortMappingRow = {
		hostIp: string;
		hostPort: string;
		containerPort: string;
		protocol: 'tcp' | 'udp';
	};
</script>

<script lang="ts">
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { m } from '#lib/paraglide/messages.js';

	import RowListEditor from './row-list-editor.svelte';

	let {
		rows = $bindable([]),
		disabled = false
	}: {
		rows?: PortMappingRow[];
		disabled?: boolean;
	} = $props();
</script>

<RowListEditor
	bind:rows
	{disabled}
	createRow={() => ({ hostIp: '', hostPort: '', containerPort: '', protocol: 'tcp' })}
>
	{#snippet children(row)}
		<Input
			type="text"
			placeholder={m.host_ip_placeholder()}
			bind:value={row.hostIp}
			{disabled}
			mono
			class="flex-1"
			title={m.host()}
		/>
		<Input
			type="text"
			placeholder={m.notifications_signal_port_placeholder()}
			bind:value={row.hostPort}
			{disabled}
			mono
			class="flex-1"
		/>
		<span class="hidden text-muted-foreground sm:inline">→</span>
		<Input
			type="text"
			placeholder={m.container_port_placeholder()}
			bind:value={row.containerPort}
			{disabled}
			mono
			class="flex-1"
		/>
		<Select.Root
			type="single"
			value={row.protocol}
			{disabled}
			onValueChange={(value) => (row.protocol = value === 'udp' ? 'udp' : 'tcp')}
		>
			<Select.Trigger class="w-full sm:w-24" aria-label={m.protocol()}>
				{row.protocol === 'udp' ? m.protocol_udp() : m.protocol_tcp()}
			</Select.Trigger>
			<Select.Content>
				<Select.Item value="tcp">{m.protocol_tcp()}</Select.Item>
				<Select.Item value="udp">{m.protocol_udp()}</Select.Item>
			</Select.Content>
		</Select.Root>
	{/snippet}
</RowListEditor>
