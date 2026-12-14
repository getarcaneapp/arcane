import type { Webhook, WebhookTarget } from '../webhook';
import type { CreateRequest, UpdateRequest } from './pagination';

export type WebhookWritable = 'name' | 'targetType' | 'actionType' | keyof WebhookTarget | 'enabled';

export type WebhookCreate = CreateRequest<Webhook, WebhookWritable, 'name' | 'targetType' | 'actionType' | 'targetId'>;

export type WebhookUpdate = UpdateRequest<Webhook, 'enabled' | keyof WebhookTarget>;
