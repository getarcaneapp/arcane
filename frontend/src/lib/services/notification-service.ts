import type {
	EmailTemplate,
	EmailTemplatePreview,
	NotificationSettings,
	NotificationTestResponse
} from '#lib/types/notification.js';
import type { NotificationSettingsUpsert } from '#lib/types/ui/notification.js';

import BaseAPIService from './api-service';

class NotificationService extends BaseAPIService {
	async getSettings(): Promise<NotificationSettings[]> {
		const res = await this.api.get<NotificationSettings[]>('/notifications/settings');
		return res.data;
	}

	async updateSettings(settings: NotificationSettingsUpsert): Promise<NotificationSettings> {
		const res = await this.api.post<NotificationSettings>('/notifications/settings', settings);
		return res.data;
	}

	async getDefaultEmailTemplate(): Promise<EmailTemplate> {
		return this.handleResponse(this.api.get('/notifications/email/template/default'));
	}

	/** Renders a test type's sample email with the template; an invalid template is rejected, not replaced. */
	async previewEmailTemplate(template: EmailTemplate, type: string): Promise<EmailTemplatePreview> {
		return this.handleResponse(this.api.post('/notifications/email/template/preview', { ...template, type }));
	}

	async testNotification(provider: string, type: string): Promise<NotificationTestResponse> {
		return this.handleResponse(
			this.api.post(`/notifications/settings/${provider}`, undefined, {
				params: { action: 'test', type }
			})
		);
	}
}

export const notificationService = new NotificationService();
