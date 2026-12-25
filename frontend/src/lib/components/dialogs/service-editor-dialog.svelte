<script lang="ts">
	import { untrack } from 'svelte';

	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import EnvironmentDestinationSelect from '#lib/components/form/environment-destination-select.svelte';
	import FormInput from '#lib/components/form/form-input.svelte';
	import KeyValueEditor, { type KeyValueRow } from '#lib/components/form/key-value-editor.svelte';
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
	import { preventDefault } from '#lib/utils/settings.svelte.js';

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

	type TextFieldState = {
		value: string;
		error: string;
	};

	type ServiceEditorMode = 'replicated' | 'global' | 'replicated-job' | 'global-job';

	type ServicePortDraft = {
		target: string;
		published: string;
		protocol: string;
		original?: SwarmServicePortRaw;
	};

	type ServiceMountDraft = {
		type: string;
		source: string;
		target: string;
		original?: SwarmServiceMountRaw;
	};

	type ServiceEnvDraft = KeyValueRow & {
		original?: string;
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

	type ServiceEditorFormState = {
		name: TextFieldState;
		image: TextFieldState;
		mode: ServiceEditorMode;
		replicas: TextFieldState;
		command: TextFieldState;
		args: TextFieldState;
		workingDir: TextFieldState;
		user: TextFieldState;
		hostname: TextFieldState;
		ports: ServicePortDraft[];
		envVars: ServiceEnvDraft[];
		mounts: ServiceMountDraft[];
		labels: KeyValueRow[];
		baseSpec: Record<string, unknown>;
	};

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

	function createTextField(value?: string | null): TextFieldState {
		return { value: value ?? '', error: '' };
	}

	function createEmptyFormState(): ServiceEditorFormState {
		return {
			name: createTextField(),
			image: createTextField(),
			mode: 'replicated',
			replicas: createTextField('1'),
			command: createTextField(),
			args: createTextField(),
			workingDir: createTextField(),
			user: createTextField(),
			hostname: createTextField(),
			ports: [],
			envVars: [],
			mounts: [],
			labels: [],
			baseSpec: {}
		};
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

	function createFormState(spec: SwarmServiceSpecRaw | null): ServiceEditorFormState {
		if (!spec) return createEmptyFormState();

		const containerSpec = spec.TaskTemplate?.ContainerSpec ?? {};
		const serviceMode = spec.Mode ?? {};
		let mode: ServiceEditorMode = 'replicated';
		if (serviceMode.Global) mode = 'global';
		if (serviceMode.ReplicatedJob) mode = 'replicated-job';
		if (serviceMode.GlobalJob) mode = 'global-job';

		return {
			name: createTextField(spec.Name),
			image: createTextField(containerSpec.Image),
			mode,
			replicas: createTextField(String(serviceMode.Replicated?.Replicas ?? 1)),
			command: createTextField(containerSpec.Command?.join(' ')),
			args: createTextField(containerSpec.Args?.join(' ')),
			workingDir: createTextField(containerSpec.Dir),
			user: createTextField(containerSpec.User),
			hostname: createTextField(containerSpec.Hostname),
			ports:
				spec.EndpointSpec?.Ports?.map((port) => ({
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
			labels: spec.Labels ? Object.entries(spec.Labels).map(([key, value]) => ({ key, value: String(value) })) : [],
			baseSpec: structuredClone(spec as Record<string, unknown>)
		};
	}

	const form = $state<ServiceEditorFormState>(untrack(() => createFormState(parseInitialSpec(initialSpec))));

	function ensureRecord(parent: Record<string, unknown>, key: string): Record<string, unknown> {
		const existing = asRecord(parent[key]);
		if (existing) return existing;
		const created: Record<string, unknown> = {};
		parent[key] = created;
		return created;
	}

	function assignOptional(target: Record<string, unknown>, key: string, value: string) {
		const trimmed = value.trim();
		if (trimmed) {
			target[key] = trimmed;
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
		if (!form.name.value.trim()) {
			form.name.error = m.common_name_required();
			return;
		}
		if (!form.image.value.trim()) {
			form.image.error = m.image_is_required();
			return;
		}

		const spec: Record<string, unknown> = $state.snapshot(form.baseSpec);
		spec['Name'] = form.name.value.trim();

		const taskTemplate = ensureRecord(spec, 'TaskTemplate');
		const containerSpec = ensureRecord(taskTemplate, 'ContainerSpec');
		containerSpec['Image'] = form.image.value.trim();

		const baseMode = asRecord(spec['Mode']);
		if (form.mode === 'replicated') {
			const replicas = parseInt(form.replicas.value, 10);
			spec['Mode'] = { Replicated: { Replicas: Number.isNaN(replicas) ? 1 : Math.max(0, replicas) } };
		} else if (form.mode === 'global') {
			spec['Mode'] = { Global: {} };
		} else if (form.mode === 'replicated-job') {
			spec['Mode'] = { ReplicatedJob: structuredClone(asRecord(baseMode?.['ReplicatedJob']) ?? {}) };
		} else {
			spec['Mode'] = { GlobalJob: structuredClone(asRecord(baseMode?.['GlobalJob']) ?? {}) };
		}

		assignWords(containerSpec, 'Command', form.command.value);
		assignWords(containerSpec, 'Args', form.args.value);
		assignOptional(containerSpec, 'Dir', form.workingDir.value);
		assignOptional(containerSpec, 'User', form.user.value);
		assignOptional(containerSpec, 'Hostname', form.hostname.value);

		const filteredEnvVars = form.envVars.filter((entry) => entry.key.trim());
		if (filteredEnvVars.length > 0) {
			containerSpec['Env'] = filteredEnvVars.map((entry) =>
				!entry.value && entry.key === entry.original ? entry.key : `${entry.key}=${entry.value}`
			);
		} else {
			delete containerSpec['Env'];
		}

		const filteredMounts = $state
			.snapshot(form.mounts)
			.filter(
				(mount) =>
					mount.target.trim() &&
					(mount.source.trim() || (mount.type === mount.original?.Type && !mount.original?.Source))
			);
		if (filteredMounts.length > 0) {
			containerSpec['Mounts'] = filteredMounts.map((mount) => ({
				...(mount.type === mount.original?.Type ? mount.original : { ReadOnly: mount.original?.ReadOnly }),
				Type: mount.type,
				Source: mount.source,
				Target: mount.target
			}));
		} else {
			delete containerSpec['Mounts'];
		}

		const filteredLabels = form.labels.filter((label) => label.key.trim());
		if (filteredLabels.length > 0) {
			const nextLabels: Record<string, string> = {};
			filteredLabels.forEach((label) => {
				nextLabels[label.key] = label.value;
			});
			spec['Labels'] = nextLabels;
		} else {
			delete spec['Labels'];
		}

		const filteredPorts = $state.snapshot(form.ports).filter((port) => port.target.trim());
		if (filteredPorts.length > 0) {
			const endpointSpec = ensureRecord(spec, 'EndpointSpec');
			endpointSpec['Ports'] = filteredPorts.map((port) => ({
				...port.original,
				TargetPort: parseInt(port.target, 10),
				PublishedPort: port.published ? parseInt(port.published, 10) : undefined,
				Protocol: port.protocol
			}));
		} else {
			const endpointSpec = asRecord(spec['EndpointSpec']);
			if (endpointSpec) {
				delete endpointSpec['Ports'];
			}
		}

		onSubmit({ spec });
	}

	function handleOpenChange(newOpenState: boolean) {
		open = newOpenState;
	}
</script>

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
			<FormInput input={form.name} label={m.common_name()} placeholder="my-service" disabled={isLoading} />
			<FormInput
				input={form.image}
				label={m.swarm_service_form_image_label()}
				placeholder={m.nginx_latest_placeholder()}
				disabled={isLoading}
			/>
		</div>

		<div class="grid grid-cols-2 gap-4">
			<FormInput label={m.swarm_mode()}>
				<Select.Root type="single" bind:value={form.mode} disabled={isLoading || isJobMode(form.mode)}>
					<Select.Trigger class="w-full">
						<span>{getSwarmServiceModeLabel(form.mode)}</span>
					</Select.Trigger>
					<Select.Content>
						<Select.Item value="replicated" label={m.swarm_service_mode_replicated()}>
							{m.swarm_service_mode_replicated()}
						</Select.Item>
						<Select.Item value="global" label={m.global()}>{m.global()}</Select.Item>
					</Select.Content>
				</Select.Root>
			</FormInput>

			{#if form.mode === 'replicated'}
				<FormInput input={form.replicas} label={m.swarm_replicas()} type="number" disabled={isLoading} />
			{/if}
		</div>

		<Accordion.Root class="w-full" type="multiple">
			<div class="space-y-5">
				<Accordion.Item value="ports">
					<Accordion.Trigger>{m.common_ports()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<RowListEditor
								bind:rows={form.ports}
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
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<Accordion.Item value="env">
					<Accordion.Trigger>{m.common_environment_variables()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<KeyValueEditor
								bind:rows={form.envVars}
								addLabel={m.swarm_service_form_add_variable()}
								disabled={isLoading}
							/>
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<Accordion.Item value="mounts">
					<Accordion.Trigger>{m.swarm_service_form_mounts()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="pt-6 pb-5">
							<RowListEditor
								bind:rows={form.mounts}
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
						</div>
					</Accordion.Content>
				</Accordion.Item>

				<LabelsAccordionItem
					bind:rows={form.labels}
					keyPlaceholder={m.swarm_service_form_key_placeholder()}
					disabled={isLoading}
					class="pt-6 pb-5"
				/>

				<Accordion.Item value="advanced">
					<Accordion.Trigger>{m.swarm_service_form_advanced()}</Accordion.Trigger>
					<Accordion.Content>
						<div class="space-y-5 pt-6 pb-5">
							<FormInput input={form.command} label={m.common_command()} placeholder="/bin/sh" disabled={isLoading} />
							<FormInput input={form.args} label={m.common_args()} placeholder="-c echo hello" disabled={isLoading} />
							<FormInput
								input={form.workingDir}
								label={m.common_working_directory()}
								placeholder="/app"
								disabled={isLoading}
							/>
							<FormInput input={form.user} label={m.common_user()} placeholder="1000:1000" disabled={isLoading} />
							<FormInput input={form.hostname} label={m.hostname()} placeholder="my-service" disabled={isLoading} />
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
