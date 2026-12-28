import { openConfirmDialog } from '#lib/components/confirm-dialog/index.js';
import { m } from '#lib/paraglide/messages.js';
import { deployOptionsStore, type DeployOptionsState } from '#lib/stores/deploy-options.store.svelte.js';

export function confirmProjectRedeploy(run: (policy: DeployOptionsState['pullPolicy']) => Promise<void>) {
	const pullPolicy = deployOptionsStore.pullPolicy;
	const policyLabels = {
		missing: m.deploy_pull_policy_missing(),
		always: m.deploy_pull_policy_always(),
		never: m.deploy_pull_policy_never()
	};
	openConfirmDialog({
		title: m.common_redeploy_title({ resource: m.resource_project() }),
		message: m.confirm_redeploy_project_message({ policy: policyLabels[pullPolicy] }),
		confirm: {
			label: m.common_redeploy(),
			action: (checkboxStates) => run(checkboxStates['pullLatest'] === true ? 'always' : pullPolicy)
		},
		checkboxes:
			pullPolicy === 'always' ? undefined : [{ id: 'pullLatest', label: m.pull_latest_images_this_redeploy() }]
	});
}
