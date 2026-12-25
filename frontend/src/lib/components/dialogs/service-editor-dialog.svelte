<script lang="ts">
	import { untrack } from 'svelte';
	import { z } from 'zod/v4';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import FormInput from '#lib/components/form/form-input.svelte';
	import KeyValueEditor from '#lib/components/form/key-value-editor.svelte';
	import RowListEditor from '#lib/components/form/row-list-editor.svelte';
	import LabelsAccordionItem from '#lib/components/sheets/labels-accordion-item.svelte';
	import * as Accordion from '#lib/components/ui/accordion/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { ResponsiveDialog } from '#lib/components/ui/responsive-dialog/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import type { EnvironmentRef } from '#lib/stores/environment.store.svelte.js';
	import { getSwarmServiceModeLabel } from '#lib/utils/docker.js';
	import { portText } from '#lib/utils/port-schema.js';
	import { createForm, preventDefault } from '#lib/utils/settings.svelte.js';

	type ServiceEditorPayload = {
		spec: Record<string, unknown>;
		options?: Record<string, unknown>;
	};

	type ServiceEditorDialogProps = {
		open: boolean;
		environmentId?: string;
		environments?: EnvironmentRef[];
		environmentPermission?: string;
		title: string;
		description: string;
		submitLabel: string;
		submitAction?: 'save' | 'create' | 'update';
		initialSpec: string;
		isLoading: boolean;
		onSubmit: (payload: ServiceEditorPayload) => void;
	};

	type SwarmServiceMountRaw = {
		Type?: string;
		Source?: string;
		Target?: string;
		ReadOnly?: boolean;
	};

	type SwarmServicePortRaw = {
		TargetPort?: number;
		PublishedPort?: number;
		Protocol?: string;
	};

	type SwarmServiceSpecRaw = {
		Name?: string;
		Mode?: {
			Replicated?: {
				Replicas?: number;
			};
			Global?: Record<string, unknown>;
			ReplicatedJob?: {
				MaxConcurrent?: number;
				TotalCompletions?: number;
			};
			GlobalJob?: Record<string, unknown>;
		};
		TaskTemplate?: {
			ContainerSpec?: {
				Image?: string;
				Command?: string[];
				Args?: string[];
				Dir?: string;
				User?: string;
				Hostname?: string;
				Env?: string[];
				Mounts?: SwarmServiceMountRaw[];
			};
		};
		Labels?: Record<string, string>;
		EndpointSpec?: {
			Ports?: SwarmServicePortRaw[];
		};
	};

	const required = (field: () => string) => m.common_field_required({ field: field() });

	const portSchema = z
		.object({
			target: portText(1),
			// Docker picks the published port when it is 0 or missing.
			published: portText(0),
			protocol: z.string(),
			original: z.custom<SwarmServicePortRaw>().optional()
		})
		.refine((port) => port.target || !port.published, {
			path: ['target'],
			error: () => required(m.ports_container_port)
		});

	const keyValueSchema = z.object({ key: z.string(), value: z.string() });
	const hasKeyOrIsBlank = (row: z.infer<typeof keyValueSchema>) => !!row.key.trim() || !row.value;
	const missingKey = { path: ['key'], error: () => required(m.key) };

	// Docker creates an anonymous volume when a volume has no source, but not for a read-only mount.
	function mountNeedsSource(type: string, original?: SwarmServiceMountRaw): boolean {
		if (type === original?.Type && !original.Source) return false;
		return type !== 'volume' || !!original?.ReadOnly;
	}

	const mountSchema = z
		.object({
			// Services created elsewhere can use mount types this editor does not offer.
			type: z.string(),
			source: z.string(),
			target: z.string(),
			original: z.custom<SwarmServiceMountRaw>().optional()
		})
		.superRefine((mount, ctx) => {
			const hasSource = !!mount.source.trim();
			const hasTarget = !!mount.target.trim();
			if (hasSource && !hasTarget) {
				ctx.addIssue({ code: 'custom', path: ['target'], message: required(m.container_path) });
			}
			if (hasTarget && !hasSource && mountNeedsSource(mount.type, mount.original)) {
				ctx.addIssue({ code: 'custom', path: ['source'], message: required(m.container_source_path_or_volume) });
			}
		});

	const formSchema = z
		.object({
			name: z
				.string()
				.trim()
				.min(1, { error: () => m.common_name_required() }),
			image: z
				.string()
				.trim()
				.min(1, { error: () => m.image_is_required() }),
			mode: z.enum(['replicated', 'global', 'replicated-job', 'global-job']),
			// A cleared number input holds null, which only matters while the field is shown.
			replicas: z
				.number()
				.nullable()
				.transform((value) => value ?? undefined),
			command: z.string(),
			args: z.string(),
			workingDir: z.string().trim(),
			user: z.string().trim(),
			hostname: z.string().trim(),
			ports: z.array(portSchema),
			envVars: z.array(keyValueSchema.extend({ original: z.string().optional() }).refine(hasKeyOrIsBlank, missingKey)),
			mounts: z.array(mountSchema),
			labels: z.array(keyValueSchema.refine(hasKeyOrIsBlank, missingKey))
		})
		.refine((data) => data.mode !== 'replicated' || z.int().min(0).safeParse(data.replicas).success, {
			path: ['replicas'],
			error: () => m.non_negative_integer()
		});

	type ServiceEditorFormValues = z.infer<typeof formSchema>;
	type ServiceEditorMode = ServiceEditorFormValues['mode'];

	let {
		open = $bindable(false),
		environmentId = $bindable(),
		environments,
		environmentPermission,
		title,
		description,
		submitLabel,
		submitAction = 'save',
		initialSpec,
		isLoading,
		onSubmit
	}: ServiceEditorDialogProps = $props();
	void open;

	function asRecord(value: unknown): Record<string, unknown> | undefined {
		return value && typeof value === 'object' && !Array.isArray(value) ? (value as Record<string, unknown>) : undefined;
	}

	function isJobMode(mode: ServiceEditorMode): boolean {
		return mode === 'replicated-job' || mode === 'global-job';
	}

	let specParseError = $state<string | null>(null);

	function parseInitialSpec(specText: string): SwarmServiceSpecRaw | null {
		if (!specText.trim()) return null;

		try {
			const parsed = JSON.parse(specText) as unknown;
			return asRecord(parsed) as SwarmServiceSpecRaw;
		} catch (error) {
			specParseError = error instanceof Error ? error.message : String(error);
			return null;
		}
	}

	function createFormValues(spec: SwarmServiceSpecRaw | null): ServiceEditorFormValues {
		const containerSpec = spec?.TaskTemplate?.ContainerSpec ?? {};
		const serviceMode = spec?.Mode ?? {};
		let mode: ServiceEditorMode = 'replicated';
		if (serviceMode.Global) mode = 'global';
		if (serviceMode.ReplicatedJob) mode = 'replicated-job';
		if (serviceMode.GlobalJob) mode = 'global-job';

		return {
			name: spec?.Name ?? '',
			image: containerSpec.Image ?? '',
			mode,
			replicas: serviceMode.Replicated?.Replicas ?? 1,
			command: containerSpec.Command?.join(' ') ?? '',
			args: containerSpec.Args?.join(' ') ?? '',
			workingDir: containerSpec.Dir ?? '',
			user: containerSpec.User ?? '',
			hostname: containerSpec.Hostname ?? '',
			ports:
				spec?.EndpointSpec?.Ports?.map((port) => ({
					target: String(port.TargetPort ?? ''),
					published: port.PublishedPort ? String(port.PublishedPort) : '',
					protocol: port.Protocol || 'tcp',
					original: port
				})) ?? [],
			envVars: (containerSpec.Env ?? []).map((envEntry) => {
				const [key, ...valueParts] = envEntry.split('=');
				return { key: key ?? '', value: valueParts.join('='), original: envEntry };
			}),
			mounts: (containerSpec.Mounts ?? []).map((mount) => ({
				type: mount.Type || 'volume',
				source: mount.Source ?? '',
				target: mount.Target ?? '',
				original: mount
			})),
			labels: Object.entries(spec?.Labels ?? {}).map(([key, value]) => ({ key, value: String(value) }))
		};
	}

	// Holds the fields this editor does not show, so saving keeps them.
	const baseSpec = untrack(() => parseInitialSpec(initialSpec));
	const form = createForm(formSchema, createFormValues(baseSpec));
	const inputs = form.inputs;

	const rowSections = { ports: 'ports', envVars: 'env', mounts: 'mounts', labels: 'labels' } as const;
	let openSections = $state<string[]>([]);

	function openInvalidSections() {
		const invalid = Object.entries(rowSections)
			.filter(([key]) => inputs[key as keyof typeof rowSections].error)
			.map(([, section]) => section);
		openSections = [...new Set([...openSections, ...invalid])];
	}

	function ensureRecord(parent: Record<string, unknown>, key: string): Record<string, unknown> {
		const existing = asRecord(parent[key]);
		if (existing) return existing;
		const created: Record<string, unknown> = {};
		parent[key] = created;
		return created;
	}

	function assignOptional(target: Record<string, unknown>, key: string, value: string) {
		if (value) {
			target[key] = value;
			return;
		}
		delete target[key];
	}

	function assignWords(target: Record<string, unknown>, key: string, value: string) {
		const original = Array.isArray(target[key]) ? (target[key] as string[]) : [];
		if (value === original.join(' ')) return;

		const words = value.trim().split(' ').filter(Boolean);
		if (words.length > 0) {
			target[key] = words;
			return;
		}
		delete target[key];
	}

	function handleSubmit() {
		const data = form.validate();
		if (!data) {
			openInvalidSections();
			return;
		}

		const spec: Record<string, unknown> = structuredClone(baseSpec ?? {});
		spec['Name'] = data.name;

		const taskTemplate = ensureRecord(spec, 'TaskTemplate');
		const containerSpec = ensureRecord(taskTemplate, 'ContainerSpec');
		containerSpec['Image'] = data.image;

		const baseMode = asRecord(spec['Mode']);
		if (data.mode === 'replicated') {
			spec['Mode'] = { Replicated: { Replicas: data.replicas } };
		} else if (data.mode === 'global') {
			spec['Mode'] = { Global: {} };
		} else if (data.mode === 'replicated-job') {
			spec['Mode'] = { ReplicatedJob: asRecord(baseMode?.['ReplicatedJob']) ?? {} };
		} else {
			spec['Mode'] = { GlobalJob: asRecord(baseMode?.['GlobalJob']) ?? {} };
		}

		// Read as typed: createForm trims, and a trimmed value no longer matches the original words.
		assignWords(containerSpec, 'Command', inputs.command.value);
		assignWords(containerSpec, 'Args', inputs.args.value);
		assignOptional(containerSpec, 'Dir', data.workingDir);
		assignOptional(containerSpec, 'User', data.user);
		assignOptional(containerSpec, 'Hostname', data.hostname);

		// Only blank rows are left out here; the schema reports half-filled ones.
		const envVars = data.envVars.filter((entry) => entry.key.trim());
		if (envVars.length > 0) {
			containerSpec['Env'] = envVars.map((entry) =>
				!entry.value && entry.key === entry.original ? entry.key : `${entry.key}=${entry.value}`
			);
		} else {
			delete containerSpec['Env'];
		}

		const mounts = data.mounts.filter((mount) => mount.target.trim());
		if (mounts.length > 0) {
			containerSpec['Mounts'] = mounts.map((mount) => ({
				...(mount.type === mount.original?.Type ? mount.original : { ReadOnly: mount.original?.ReadOnly }),
				Type: mount.type,
				Source: mount.source,
				Target: mount.target
			}));
		} else {
			delete containerSpec['Mounts'];
		}

		const labels = data.labels.filter((label) => label.key.trim());
		if (labels.length > 0) {
			spec['Labels'] = Object.fromEntries(labels.map((label) => [label.key, label.value]));
		} else {
			delete spec['Labels'];
		}

		const ports = data.ports.filter((port) => port.target);
		if (ports.length > 0) {
			const endpointSpec = ensureRecord(spec, 'EndpointSpec');
			endpointSpec['Ports'] = ports.map((port) => ({
				...port.original,
				TargetPort: Number(port.target),
				PublishedPort: port.published ? Number(port.published) : undefined,
				Protocol: port.protocol
			}));
		} else {
			const endpointSpec = asRecord(spec['EndpointSpec']);
			if (endpointSpec) {
				delete endpointSpec['Ports'];
			}
		}

		onSubmit({ spec: $state.snapshot(spec) });
	}

	function handleOpenChange(newOpenState: boolean) {
		open = newOpenState;
	}
</script>

{#snippet rowsError(error: string | null)}
	{#if error}
		<p class="mt-2 text-xs font-medium text-destructive">{error}</p>
	{/if}
{/snippet}

<ResponsiveDialog
	bind:open
	onOpenChange={handleOpenChange}
	variant="sheet"
	{title}
	{description}
	contentClass="sm:max-w-150"
>
	<form onsubmit={preventDefault(handleSubmit)} class="space-y-6 py-4">
		{#if environments}
			<EnvironmentDestinationSelect
				bind:value={environmentId}
				permission={environmentPermission}
				{environments}
				variant="field"
			/>
		{/if}
		{#if specParseError}
			<Alert.Root variant="destructive">
				<Alert.Description>{m.swarm_service_spec_parse_failed()} {specParseError}</Alert.Description>
			</Alert.Root>
		{/if}
		<div class="space-y-4">
			<FormInput input={inputs.name} label={m.common_name()} placeholder="my-service" disabled={isLoading} />
			<FormInput
				input={inputs.image}
				label={m.swarm_service_form_image_label()}
				placeholder={m.nginx_latest_placeholder()}
				disabled={isLoading}
			/>
		</div>

		<div class="grid grid-cols-2 gap-4">
			<FormInput label={m.swarm_mode()}>
				<Select.Root type="single" bind:value={inputs.mode.value} disabled={isLoading || isJobMode(inputs.mode.value)}>
					<Select.Trigger class="w-full">
						<span>{getSwarmServiceModeLabel(inputs.mode.value)}</span>
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="replicated" label={m.swarm_service_mode_replicated()}>
							{m.swarm_service_mode_replicated()}
						</Select.Item>
						<Select.Item value="global" label={m.global()}>{m.global()}</Select.Item>
					</Select.Content>
				</Select.Root>
			</FormInput>

			{#if inputs.mode.value === 'replicated'}
				<FormInput input={inputs.replicas} label={m.swarm_replicas()} type="number" disabled={isLoading} />
			{/if}
		</div>

		<Accordion.Root class="w-full" type="multiple" bind:value={openSections}>
			<div class="space-y-5">
				<Accordion.Item value="ports">
					<Accordion.Trigger>{m.common_ports()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<RowListEditor
								bind:rows={inputs.ports.value}
								disabled={isLoading}
								createRow={() => ({ target: '', published: '', protocol: 'tcp' })}
								addLabel={m.swarm_service_form_add_port()}
							>
								{#snippet children(port)}
									<Input
										placeholder={m.container_port_placeholder()}
										bind:value={port.target}
										disabled={isLoading}
										mono
										class="flex-1"
									/>
									<span class="hidden text-muted-foreground sm:inline">:</span>
									<Input
										placeholder={m.notifications_signal_port_placeholder()}
										bind:value={port.published}
										disabled={isLoading}
										mono
										class="flex-1"
									/>
									<Select.Root type="single" bind:value={port.protocol} disabled={isLoading}>
										<Select.Trigger class="w-20">
											<span class="uppercase">{port.protocol}</span>
										</Select.Trigger>
										<Select.Content>
											<Select.Item value="tcp" label={m.protocol_tcp()}>{m.protocol_tcp()}</Select.Item>
											<Select.Item value="udp" label={m.protocol_udp()}>{m.protocol_udp()}</Select.Item>
										</Select.Content>
									</Select.Root>
								{/snippet}
							</RowListEditor>
							{@render rowsError(inputs.ports.error)}
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<Accordion.Item value="env">
					<Accordion.Trigger>{m.common_environment_variables()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<KeyValueEditor
								bind:rows={inputs.envVars.value}
								addLabel={m.swarm_service_form_add_variable()}
								disabled={isLoading}
							/>
							{@render rowsError(inputs.envVars.error)}
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<Accordion.Item value="mounts">
					<Accordion.Trigger>{m.swarm_service_form_mounts()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<RowListEditor
								bind:rows={inputs.mounts.value}
								disabled={isLoading}
								createRow={() => ({ type: 'volume', source: '', target: '' })}
								addLabel={m.swarm_service_form_add_mount()}
							>
								{#snippet children(mount)}
									<Select.Root type="single" bind:value={mount.type} disabled={isLoading}>
										<Select.Trigger class="w-24">
											<span class="capitalize">{mount.type}</span>
										</Select.Trigger>
										<Select.Content>
											<Select.Item value="volume" label={m.resource_volume_cap()}>
												{m.resource_volume_cap()}
											</Select.Item>
											<Select.Item value="bind" label={m.bind()}>{m.bind()}</Select.Item>
										</Select.Content>
									</Select.Root>
									<Input
										placeholder={m.container_source_path_or_volume()}
										bind:value={mount.source}
										disabled={isLoading || mount.type === 'tmpfs'}
										mono
										class="flex-1"
									/>
									<span class="hidden text-muted-foreground sm:inline">→</span>
									<Input
										placeholder={m.container_path()}
										bind:value={mount.target}
										disabled={isLoading}
										mono
										class="flex-1"
									/>
								{/snippet}
							</RowListEditor>
							{@render rowsError(inputs.mounts.error)}
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<LabelsAccordionItem
					bind:rows={inputs.labels.value}
					keyPlaceholder={m.swarm_service_form_key_placeholder()}
					disabled={isLoading}
					class="pt-6 pb-5"
				/>
				{@render rowsError(inputs.labels.error)}

				<Accordion.Item value="advanced">
					<Accordion.Trigger>{m.swarm_service_form_advanced()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="space-y-5 pt-6 pb-5">
							<FormInput input={inputs.command} label={m.common_command()} placeholder="/bin/sh" disabled={isLoading} />
							<FormInput input={inputs.args} label={m.common_args()} placeholder="-c echo hello" disabled={isLoading} />
							<FormInput
								input={inputs.workingDir}
								label={m.common_working_directory()}
								placeholder="/app"
								disabled={isLoading}
							/>
							<FormInput input={inputs.user} label={m.common_user()} placeholder="1000:1000" disabled={isLoading} />
							<FormInput input={inputs.hostname} label={m.hostname()} placeholder="my-service" disabled={isLoading} />
						</div>
					</Accordion.Content>
				</Accordion.Item>
			</div>
		</Accordion.Root>
	</form>

	{#snippet footer()}
		<div class="flex w-full flex-row gap-2">
			<ArcaneButton action="cancel" type="button" class="flex-1" onclick={() => (open = false)} disabled={isLoading} />
			<ArcaneButton
				action={submitAction}
				type="button"
				class="flex-1"
				disabled={isLoading}
				loading={isLoading}
				onclick={handleSubmit}
				customLabel={submitLabel}
			/>
		</div>
	{/snippet}
</ResponsiveDialog>
