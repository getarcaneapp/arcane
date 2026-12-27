export type BuiltinDashboardWidgetType =
	| 'healthy'
	| 'attentionCount'
	| 'updates'
	| 'risk'
	| 'reclaimableTotal'
	| 'environments'
	| 'attention'
	| 'activity'
	| 'jobs'
	| 'reclaimable'
	| 'memory'
	| 'network';

export type CustomDashboardWidgetType =
	| 'resourceQuery'
	| 'resource'
	| 'containerStats'
	| 'containerLogs'
	| 'environment';

export type DashboardWidgetType = BuiltinDashboardWidgetType | CustomDashboardWidgetType | 'plugin';
