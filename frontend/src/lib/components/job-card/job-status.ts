import type { JobStatus } from '@getarcaneapp/types';

import { m } from '#lib/paraglide/messages.js';
export function jobStatusLabel(status: string, isWorker = false): string {
	const labels: Record<string, () => string> = {
		queued: m.jobs_status_queued,
		waiting: m.jobs_status_waiting,
		running: m.jobs_status_running,
		retrying: m.jobs_status_retrying,
		succeeded: m.jobs_status_succeeded,
		partial: m.jobs_status_partial,
		skipped: m.jobs_status_skipped,
		failed: m.jobs_status_failed,
		needs_attention: isWorker ? m.jobs_status_needs_attention : m.jobs_status_failed,
		canceled: m.jobs_status_canceled,
		healthy: m.jobs_status_healthy,
		degraded: m.jobs_status_degraded,
		stopped: m.jobs_status_stopped,
		starting: m.jobs_status_starting
	};
	return labels[status]?.() ?? m.jobs_status_unknown();
}

export function jobStepLabel(name: string): string {
	const labels: Record<string, () => string> = {
		prepare: m.jobs_step_prepare,
		discover: m.jobs_step_discover,
		check: m.jobs_step_check,
		scan: m.jobs_step_scan,
		patch: m.jobs_step_patch,
		sync: m.jobs_step_sync,
		backup: m.jobs_step_backup,
		tags: m.jobs_step_tags,
		finalize: m.jobs_step_finalize,
		resume: m.jobs_step_resume,
		candidates: m.jobs_step_candidates,
		plan: m.jobs_step_plan,
		apply: m.jobs_step_apply
	};
	return labels[name]?.() ?? name;
}

export function jobNameLabel(job: Pick<JobStatus, 'id' | 'name'>): string {
	const [group = '', ...target] = job.id.split(':');
	const labels: Record<string, () => string> = {
		'gitops-sync': m.gitops,
		'volume-backup': m.jobs_volume_backup_group,
		'system-backup': m.jobs_system_backup_group,
		'environment-health': m.jobs_health_check,
		'auto-update': m.auto_update,
		'image-polling': m.image_update_watcher,
		'scheduled-prune': m.scheduled_prune,
		'auto-heal': m.notifications_test_auto_heal_notification,
		'vulnerability-scan': m.activity_type_vulnerability_scan,
		'vulnerability-risk': m.vulnerability_risk,
		'auto-patch': m.image_auto_patch,
		'analytics-heartbeat': m.analytics_heartbeat,
		'docker-client-refresh': m.docker_client_refresh,
		'event-cleanup': m.event_cleanup,
		'upgrade-log-cleanup': m.upgrade_log_cleanup,
		'expired-sessions-cleanup': m.expired_sessions_cleanup,
		'filesystem-watcher': m.filesystem_watcher,
		'ldap-sync': m.ldap_sync,
		'provider-refresh': m.secret_provider_refresh
	};
	if (group === 'environment-health' && target.length) return m.jobs_health_check();
	const label = labels[group]?.();
	if (!label) return job.name;
	return target.length ? m.jobs_dynamic_job_name({ name: label, target: target.join(':') }) : label;
}

export function scheduleLabel(value: string): string {
	if (value === '0 * * * *') return m.jobs_cron_example_hourly();
	if (value === '0 */6 * * *') return m.jobs_cron_example_every_6hours();
	if (value === '0 0 * * *') return m.jobs_cron_example_daily();
	const minutes = Number(/^\*\/(\d+) \* \* \* \*$/.exec(value)?.[1]);
	if (minutes > 1 && minutes < 60 && 60 % minutes === 0) {
		return m.every_n_minutes({ count: minutes });
	}
	const daily = /^([0-5]?\d) ([01]?\d|2[0-3]) \* \* \*$/.exec(value);
	if (daily?.[1] && daily[2])
		return m.daily_at_time({ time: `${daily[2].padStart(2, '0')}:${daily[1].padStart(2, '0')}` });
	return value;
}

export function jobStatusTone(status: string | undefined): 'green' | 'red' | 'amber' | 'blue' | 'gray' {
	switch (status) {
		case 'succeeded':
		case 'healthy':
			return 'green';
		case 'failed':
		case 'needs_attention':
		case 'stopped':
			return 'red';
		case 'partial':
		case 'degraded':
		case 'retrying':
		case 'waiting':
			return 'amber';
		case 'running':
		case 'queued':
		case 'starting':
			return 'blue';
		default:
			return 'gray';
	}
}
