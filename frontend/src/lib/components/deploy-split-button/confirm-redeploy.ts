import type { Project } from '@getarcaneapp/types';

import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import { deployOptionsStore, type DeployOptionsState } from '#lib/stores/deploy-options.store.svelte.js';

const MAX_LISTED_POLICIES = 5;

function declaredPullPolicies(project: Project | undefined): Map<string, string> {
	const policies = new Map<string, string>();
	const add = (name: string, value: string | undefined) => {
		const policy = value?.trim().toLowerCase() ?? '';
		policies.set(name, policy === 'if_not_present' ? 'missing' : policy);
	};
	for (const service of project?.runtimeServices ?? []) {
		if (service.serviceConfig) add(service.name, service.serviceConfig.pull_policy);
	}
	for (const job of project?.jobs ?? []) {
		if (!job.disabled && !job.hasBuild) add(job.name, job.pullPolicy);
	}
	return policies;
}

export function confirmProjectRedeploy(
	name: string,
	project: Project | undefined,
	run: (policy: DeployOptionsState['pullPolicy']) => Promise<void>
) {
	const pullPolicy = deployOptionsStore.pullPolicy;
	const policyLabels: Record<string, string> = {
		missing: m.deploy_pull_policy_missing(),
		always: m.deploy_pull_policy_always(),
		never: m.deploy_pull_policy_never()
	};
	const policies = declaredPullPolicies(project);
	const declared = [...policies].filter(([, policy]) => policy).sort(([a], [b]) => a.localeCompare(b));
	const allDeclared = declared.length > 0 && declared.length === policies.size;
	const [shared, ...others] = new Set(declared.map(([, policy]) => policy));
	const sharedPolicy = allDeclared && others.length === 0 ? shared : undefined;

	let policyText = policyLabels[pullPolicy] ?? pullPolicy;
	if (sharedPolicy) {
		policyText = policyLabels[sharedPolicy] ?? sharedPolicy;
	} else if (declared.length > 0) {
		const listed = declared.slice(0, MAX_LISTED_POLICIES).map(([service, policy]) => `${service}: ${policy}`);
		if (declared.length > listed.length) listed.push(m.count_more({ count: declared.length - listed.length }));
		policyText = allDeclared ? listed.join(', ') : `${policyText} (${listed.join(', ')})`;
	}

	const showCheckbox = allDeclared || pullPolicy !== 'always';
	const pullLatest = {
		id: 'pullLatest',
		label: m.pull_latest_images_this_redeploy(),
		initialState: sharedPolicy === 'always',
		disabled: allDeclared
	};
	openConfirmDialog({
		title: m.common_redeploy_title({ resource: name }),
		message: m.confirm_redeploy_project_message({ policy: policyText }),
		confirm: {
			label: m.common_redeploy(),
			action: (checkboxStates) => run(!allDeclared && checkboxStates['pullLatest'] === true ? 'always' : pullPolicy)
		},
		checkboxes: showCheckbox ? [pullLatest] : undefined
	});
}
