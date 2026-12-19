import * as wailsHTTP from '../../../bindings/github.com/dev0hq/dev0/internal/app/httpapi';
import type * as whttp from '../../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';
import { invoke } from '../../lib/invoke';
import type { HTTPRequestSpec, HTTPResponseSpec, WebhookEvent, WebhookSnapshot } from '../../lib/types';

export const httpApi = {
  sendHTTPRequest: (req: HTTPRequestSpec) =>
    invoke<HTTPResponseSpec>('HTTPAPI', 'SendHTTPRequest', () =>
      wailsHTTP.SendHTTPRequest(req as unknown as whttp.Request),
    ),
  startWebhookCatcher: (port = 4040) =>
    invoke<void>('HTTPAPI', 'StartWebhookCatcher', () => wailsHTTP.StartWebhookCatcher(port)),
  stopWebhookCatcher: () =>
    invoke<void>(
      'HTTPAPI',
      'StopWebhookCatcher',
      () => wailsHTTP.StopWebhookCatcher(),
      () => undefined,
    ),
  webhookStatus: () =>
    invoke<WebhookSnapshot>(
      'HTTPAPI',
      'WebhookStatus',
      () => wailsHTTP.WebhookStatus(),
      () => ({ running: false, port: 4040, events: [] }),
    ),
  webhookSummaries: () =>
    invoke<WebhookSnapshot>(
      'HTTPAPI',
      'WebhookSummaries',
      () => wailsHTTP.WebhookSummaries(),
      () => ({ running: false, port: 4040, events: [] }),
    ),
  getWebhookEvent: (id: string) =>
    invoke<WebhookEvent>(
      'HTTPAPI',
      'GetWebhookEvent',
      () => wailsHTTP.GetWebhookEvent(id),
      () => {
        throw new Error('Not available in preview');
      },
    ),
  clearWebhooks: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearWebhooks',
      () => wailsHTTP.ClearWebhooks(),
      () => undefined,
    ),
  replayWebhook: (eventId: string, targetUrl: string) =>
    invoke<HTTPResponseSpec>('HTTPAPI', 'ReplayWebhook', () => wailsHTTP.ReplayWebhook(eventId, targetUrl)),
};
