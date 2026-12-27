<script lang="ts">
	import { ArcaneButton } from '#lib/components/arcane-button/index.js';
	import LazyCodeEditor from '#lib/components/code-editor/lazy-editor.svelte';
	import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
	import TextInputWithLabel from '#lib/components/form/text-input-with-label.svelte';
	import SettingsRow from '#lib/components/settings/settings-row.svelte';
	import { EyeOnIcon, ResetIcon, TemplateIcon } from '#lib/icons/index.js';
	import { m } from '#lib/paraglide/messages.js';
	import { notificationService } from '#lib/services/notification-service.js';
	import type { EmailTemplatePreview } from '#lib/types/api.js';
	import { handleApiResultWithCallbacks } from '#lib/utils/api.js';
	import { tryCatch } from '#lib/utils/try-catch.js';

	import NotificationProviderTestMenu from './notification-provider-test-menu.svelte';

	let {
		subjectTemplate = $bindable(''),
		bodyTemplate = $bindable(''),
		disabled = false
	}: {
		subjectTemplate: string;
		bodyTemplate: string;
		disabled?: boolean;
	} = $props();

	const TEMPLATE_VARIABLES =
		'{{.Subject}}, {{.Title}}, {{.Intro}}, {{.Environment}}, {{.Event}}, {{.AppURL}}, {{range .Rows}}{{.Label}} {{.Value}}{{end}}';

	let preview = $state.raw<EmailTemplatePreview | null>(null);
	let isPreviewing = $state(false);
	let isLoadingDefault = $state(false);
	// Locked while the default loads, so its late response cannot overwrite newer edits.
	const locked = $derived(disabled || isLoadingDefault);
	// Only the latest preview request may show its result, so a slow older one cannot replace a newer pick.
	let previewRequest = 0;

	async function loadDefault() {
		isLoadingDefault = true;
		await handleApiResultWithCallbacks({
			result: await tryCatch(notificationService.getDefaultEmailTemplate()),
			message: m.load_default_template_failed(),
			setLoadingState: (value) => (isLoadingDefault = value),
			onSuccess: (defaults) => {
				subjectTemplate = defaults.subjectTemplate ?? '';
				bodyTemplate = defaults.bodyTemplate ?? '';
			}
		});
	}

	function confirmLoadDefault() {
		if (!subjectTemplate.trim() && !bodyTemplate.trim()) {
			void loadDefault();
			return;
		}
		openConfirmDialog({
			title: m.load_default_template(),
			message: m.replace_template_confirm(),
			confirm: { label: m.load_default_template(), action: loadDefault }
		});
	}

	function resetTemplate() {
		subjectTemplate = '';
		bodyTemplate = '';
		preview = null;
	}

	async function showPreview(testType?: string) {
		const request = ++previewRequest;
		isPreviewing = true;
		const result = await tryCatch(
			notificationService.previewEmailTemplate({ subjectTemplate, bodyTemplate }, testType ?? 'simple')
		);
		if (request !== previewRequest) return;
		await handleApiResultWithCallbacks({
			result,
			message: m.email_preview_failed(),
			setLoadingState: (value) => (isPreviewing = value),
			onSuccess: (rendered) => {
				preview = rendered;
			}
		});
	}
</script>

<SettingsRow label={m.email_template()} description={m.email_template_description()} layout="wide">
	{#snippet children({ describedBy })}
		<div class="space-y-4">
			<TextInputWithLabel
				id="email-subject-template"
				value={subjectTemplate}
				onChange={(value) => (subjectTemplate = value)}
				label={m.subject_template()}
				placeholder={'{{.Subject}}'}
				helpText={m.subject_template_help()}
				disabled={locked}
				aria-describedby={describedBy}
			/>

			<div class="space-y-2">
				<p class="text-sm font-medium">{m.html_body_template()}</p>
				<div class="overflow-hidden rounded-md border border-border/60">
					<LazyCodeEditor
						bind:value={bodyTemplate}
						aria-describedby={describedBy}
						language="html"
						validationMode="none"
						autoHeight={true}
						statusBar={false}
						fontSize="13px"
						readOnly={locked}
						placeholder={m.html_body_template_placeholder()}
					/>
				</div>
				<p class="text-xs text-muted-foreground">
					{m.available_variables()}
					<code class="font-mono break-all">{TEMPLATE_VARIABLES}</code>
				</p>
			</div>

			<div class="flex flex-wrap gap-2">
				<ArcaneButton
					action="base"
					tone="outline"
					icon={TemplateIcon}
					customLabel={m.load_default_template()}
					loading={isLoadingDefault}
					disabled={locked}
					onclick={confirmLoadDefault}
				/>
				<ArcaneButton
					action="base"
					tone="outline"
					icon={ResetIcon}
					customLabel={m.common_reset()}
					disabled={locked || (!subjectTemplate && !bodyTemplate)}
					onclick={resetTemplate}
				/>
				<!-- Previewing needs notifications:update, which the form's disabled state reflects. -->
				<NotificationProviderTestMenu
					{disabled}
					isTesting={isPreviewing}
					onTest={showPreview}
					label={m.preview()}
					icon={EyeOnIcon}
					inline
				/>
			</div>

			{#if preview}
				<div class="overflow-hidden rounded-md border border-border/60">
					<div class="border-b border-border/60 px-4 py-2 text-sm">
						<span class="text-muted-foreground">{m.subject()}:</span>
						<span class="ml-2 font-medium break-all">{preview.subject}</span>
					</div>
					<!-- Sandboxed with no permissions, so the rendered HTML cannot run scripts or reach the app. -->
					<iframe title={m.preview()} sandbox="" srcdoc={preview.html} class="h-96 w-full bg-white"></iframe>
				</div>
			{/if}
		</div>
	{/snippet}
</SettingsRow>
