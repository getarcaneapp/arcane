import { snippetCompletion, type CompletionContext } from '@codemirror/autocomplete';
import type { Diagnostic } from '@codemirror/lint';
import type { Text } from '@codemirror/state';
import { hoverTooltip } from '@codemirror/view';

import { m } from '#lib/paraglide/messages.js';

import type { AnalysisResult, EditorContext } from './types';

// podman-systemd.unit(5), 5.8 baseline. systemd accepts additional directives and X- sections.
const shared = 'ContainersConfModule GlobalArgs PodmanArgs ServiceName';
const sections: Record<string, string> = {
	Container: `${shared} AddCapability AddDevice AddHost Annotation AppArmor AutoUpdate CgroupsMode ContainerName DNS DNSOption DNSSearch DropCapability Entrypoint Environment EnvironmentFile EnvironmentHost Exec ExposeHostPort GIDMap Group GroupAdd HealthCmd HealthInterval HealthLogDestination HealthMaxLogCount HealthMaxLogSize HealthOnFailure HealthRetries HealthStartPeriod HealthStartupCmd HealthStartupInterval HealthStartupRetries HealthStartupSuccess HealthStartupTimeout HealthTimeout HostName HttpProxy Image IP IP6 Label LogDriver LogOpt Mask Memory Mount Network NetworkAlias NoNewPrivileges Notify PidsLimit Pod PublishPort Pull ReadOnly ReadOnlyTmpfs ReloadCmd ReloadSignal Retry RetryDelay Rootfs RunInit SeccompProfile Secret SecurityLabelDisable SecurityLabelFileType SecurityLabelLevel SecurityLabelNested SecurityLabelType ShmSize StartWithPod StopSignal StopTimeout SubGIDMap SubUIDMap Sysctl Timezone Tmpfs UIDMap Ulimit Unmask User UserNS Volume WorkingDir`,
	Pod: `${shared} AddHost DNS DNSOption DNSSearch ExitPolicy GIDMap HostName IP IP6 Label Network NetworkAlias PodName PublishPort ShmSize StopTimeout SubGIDMap SubUIDMap UIDMap UserNS Volume`,
	Kube: `${shared} AutoUpdate ConfigMap ExitCodePropagation KubeDownForce LogDriver Network PublishPort SetWorkingDirectory UserNS Yaml`,
	Network: `${shared} DisableDNS DNS Driver Gateway InterfaceName Internal IPAMDriver IPRange IPv6 Label NetworkDeleteOnStop NetworkName Options Subnet`,
	Volume: `${shared} Copy Device Driver Group Image Label Options Type User VolumeName`,
	Build: `${shared} Annotation Arch AuthFile BuildArg DNS DNSOption DNSSearch Environment File ForceRM GroupAdd IgnoreFile ImageTag Label Network Pull Retry RetryDelay Secret SetWorkingDirectory Target TLSVerify Variant Volume`,
	Image: `${shared} AllTags Arch AuthFile CertDir Creds DecryptionKey Image ImageTag OS Policy Retry RetryDelay TLSVerify Variant`,
	Artifact: `${shared} Artifact AuthFile CertDir Creds DecryptionKey Quiet Retry RetryDelay TLSVerify`,
	Quadlet: 'DefaultDependencies',
	Unit: 'Description Documentation Wants Requires After Before Conflicts PartOf BindsTo ConditionPathExists StartLimitIntervalSec StartLimitBurst',
	Service:
		'Restart RestartSec TimeoutStartSec TimeoutStopSec Type ExecStartPre ExecStartPost ExecStopPost Environment EnvironmentFile MemoryMax CPUQuota User Group RemainAfterExit',
	Install: 'WantedBy RequiredBy Alias Also'
};
const generic = ['Unit', 'Service', 'Install', 'Quadlet'];
const required: Record<string, string> = { Image: 'Image', Artifact: 'Artifact', Kube: 'Yaml', Build: 'ImageTag' };
const flags = new Set(
	'EnvironmentHost HttpProxy NoNewPrivileges ReadOnly ReadOnlyTmpfs RunInit SecurityLabelDisable SecurityLabelNested StartWithPod KubeDownForce DisableDNS Internal IPv6 NetworkDeleteOnStop Copy ForceRM TLSVerify AllTags Quiet DefaultDependencies RemainAfterExit'.split(
		' '
	)
);
const choices: Record<string, string[]> = {
	Restart: ['no', 'always', 'on-failure', 'on-success', 'on-abnormal', 'on-abort', 'on-watchdog'],
	Pull: ['always', 'missing', 'never', 'newer'],
	AutoUpdate: ['registry', 'local'],
	WantedBy: ['default.target', 'multi-user.target'],
	Network: ['bridge', 'host', 'none', 'private', 'pasta', 'slirp4netns'],
	ExitPolicy: ['continue', 'stop'],
	HealthOnFailure: ['none', 'kill', 'restart', 'stop']
};
const docs: Record<string, () => string> = {
	Image: m.image_guide,
	ContainerName: m.container_name_description,
	Memory: m.podman_pod_size_description,
	ShmSize: m.podman_pod_size_description,
	Volume: m.volume_guide,
	Network: m.network_guide,
	Pod: m.pod_guide,
	Secret: m.secret_guide,
	PublishPort: m.port_format,
	Environment: m.environment_guide,
	Yaml: m.yaml_guide,
	WantedBy: m.wanted_by_guide,
	Restart: m.restart_guide,
	AutoUpdate: m.autoupdate_guide,
	After: m.unit_dependencies_guide,
	Requires: m.unit_dependencies_guide,
	Wants: m.unit_dependencies_guide
};
const fileTypes: Record<string, string[]> = {
	Image: ['image', 'build'],
	Network: ['network'],
	Volume: ['volume'],
	Pod: ['pod'],
	Yaml: ['yaml', 'yml'],
	EnvironmentFile: ['env'],
	File: ['containerfile']
};
export type QuadletContext = NonNullable<EditorContext['quadlet']>;

function sectionName(type: string) {
	return type.charAt(0).toUpperCase() + type.slice(1);
}
function sectionAt(doc: Text, line: number) {
	for (let n = line - 1; n > 0; n--) {
		const header = doc.line(n).text.match(/^\s*\[([^\]]+)\]/);
		if (header) return header[1] ?? '';
	}
	return '';
}
function help(key: string, section: string, ctx: QuadletContext) {
	const description = docs[key]?.();
	return [m.directive_guide({ key, section, version: ctx.version }), description, choices[key]?.join(' · ')]
		.filter(Boolean)
		.join('\n');
}
export function quadletCompletions(context: CompletionContext, ctx: QuadletContext) {
	const line = context.state.doc.lineAt(context.pos);
	const text = line.text.slice(0, context.pos - line.from).trimStart();
	if (!context.explicit && !text) return null;
	const from = context.pos - text.length;
	const section = sectionAt(context.state.doc, line.number);
	if (text.startsWith('[') || !section) {
		return {
			from,
			options: [sectionName(ctx.type), ...generic].map((name) =>
				snippetCompletion(`[${name}]\n\${}`, {
					label: `[${name}]`,
					type: 'class',
					info: m.section_snippet({ section: name })
				})
			)
		};
	}
	if (!Object.hasOwn(sections, section)) return null;
	const parts = text.match(/^(\w+)\s*=\s*/);
	if (parts?.[1]) {
		const key = parts[1];
		if (!sections[section]?.split(' ').includes(key)) return null;
		const files = ctx.files.filter((file) => fileTypes[key]?.includes(file.split('.').pop()?.toLowerCase() ?? ''));
		const options = new Set([
			...(ctx.resources[key] ?? []),
			...files,
			...(flags.has(key) ? ['true', 'false'] : (choices[key] ?? []))
		]);
		return { from: from + parts[0].length, options: [...options].map((label) => ({ label, type: 'value' })) };
	}
	if (!/^\w*$/.test(text)) return null;
	return {
		from,
		options: (sections[section] ?? '')
			.split(' ')
			.filter(Boolean)
			.map((key) => ({ label: `${key}=`, type: 'property', info: help(key, section, ctx) }))
	};
}
export function quadletHover(
	getContext: () => QuadletContext | undefined,
	suppress: (view: import('@codemirror/view').EditorView) => boolean
) {
	return hoverTooltip((view, pos) => {
		const ctx = getContext();
		if (!ctx || suppress(view)) return null;
		const doc = view.state.doc;
		const line = doc.lineAt(pos);
		const match = line.text.match(/^(\s*)(\w+)\s*=/);
		const key = match?.[2];
		if (!key) return null;
		const start = line.from + (match?.[1]?.length ?? 0);
		if (pos < start || pos > start + key.length) return null;
		const section = sectionAt(doc, line.number);
		if (!Object.hasOwn(sections, section) || !sections[section]?.split(' ').includes(key)) return null;
		return {
			pos: start,
			end: start + key.length,
			above: true,
			create() {
				const dom = document.createElement('div');
				dom.className = 'arcane-hover';
				dom.textContent = help(key, section, ctx);
				return { dom };
			}
		};
	});
}

// Only offer an automatic replacement for an unambiguous one-character typo.
function closeKey(key: string, options: string[]) {
	const matches = options.filter((option) => {
		const a = key.toLowerCase(),
			b = option.toLowerCase();
		if (Math.abs(a.length - b.length) > 1) return false;
		let i = 0;
		while (i < a.length && a[i] === b[i]) i++;
		return a.slice(i + Number(a.length >= b.length)) === b.slice(i + Number(b.length >= a.length));
	});
	return matches.length === 1 ? matches[0] : undefined;
}
export function analyzeQuadlet(source: string, type: string) {
	const diagnostics: Diagnostic[] = [];
	const outlineItems: AnalysisResult['outlineItems'] = [];
	const expected = sectionName(type);
	const settings = new Map<string, string[]>();
	let section = '';
	let offset = 0;
	let main = -1;
	let continuation = false;
	for (const raw of source.split('\n')) {
		const text = raw.trim();
		const from = offset + raw.indexOf(text);
		const to = from + text.length;
		offset += raw.length + 1;
		if (!text || /^[#;]/.test(text)) continue;
		const continued = continuation;
		continuation = text.endsWith('\\');
		if (continued) continue;
		const header = text.match(/^\[([^\]]+)\]$/)?.[1];
		if (header) {
			section = header;
			if (section === expected) main = from;
			outlineItems.push({ id: String(from), label: text, path: [section], from, to, level: 0 });
			if (!generic.includes(section) && section !== expected && !section.startsWith('X-'))
				diagnostics.push({ from, to, severity: 'warning', message: m.wrong_section({ section, type }) });
			continue;
		}
		const assignment = text.match(/^([\w.-]+)\s*=\s*(.*)$/);
		const key = assignment?.[1];
		if (!section || !key) {
			diagnostics.push({ from, to, severity: 'error', message: m.expected_assignment() });
			continue;
		}
		const value = assignment?.[2] ?? '';
		if (section === expected || generic.includes(section)) {
			if (!value) settings.delete(key);
			else if (settings.has(key)) settings.get(key)?.push(value);
			else settings.set(key, [value]);
		}
		const options = Object.hasOwn(sections, section) ? sections[section]?.split(' ') : undefined;
		if (!options) continue;
		if (!options.includes(key)) {
			const fix = closeKey(key, options);
			if (fix || !generic.includes(section) || section === 'Quadlet')
				diagnostics.push({
					from,
					to: from + key.length,
					severity: 'warning',
					message: m.unknown_directive({ key, section }),
					actions: fix
						? [
								{
									name: m.use_instead({ key: fix }),
									apply(view, start, end) {
										view.dispatch({ changes: { from: start, to: end, insert: fix } });
									}
								}
							]
						: undefined
				});
			continue;
		}
		if (!value || continuation || /[%$"']/.test(value)) continue;
		if (flags.has(key) && !/^(?:true|false|yes|no|1|0|on|off)$/i.test(value))
			diagnostics.push({
				from: to - value.length,
				to,
				severity: 'error',
				message: m.expected_values({ values: 'true, false' })
			});
		if (key === 'Restart' && !choices['Restart']?.includes(value))
			diagnostics.push({
				from: to - value.length,
				to,
				severity: 'error',
				message: m.expected_values({ values: choices['Restart']?.join(', ') ?? '' })
			});
		if (
			key === 'PublishPort' &&
			!/^(?:(?:\[[^\]]+\]|[\d.]+):)?(?:[\d-]*:)?\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?$/.test(value)
		)
			diagnostics.push({ from, to, severity: 'warning', message: m.port_format() });
	}
	// Warnings, not errors: systemd drop-ins can supply these, so they must not block saving.
	if (main < 0)
		diagnostics.push({
			from: 0,
			to: Math.min(source.length, 1),
			severity: 'warning',
			message: m.required_section({ type, section: expected })
		});
	else {
		const key = required[expected];
		const location = { from: main, to: main + expected.length + 2 };
		if (key && !settings.has(key))
			diagnostics.push({ ...location, severity: 'warning', message: m.required_directive({ key, section: expected }) });
		if (expected === 'Container' && settings.has('Image') === settings.has('Rootfs'))
			diagnostics.push({ ...location, severity: 'warning', message: m.image_or_rootfs() });
	}
	return {
		settings,
		diagnostics,
		outlineItems,
		summaryPatch: { schemaStatus: 'ready' as const, schemaMessage: m.local_checks_hint() }
	};
}
