import { APP_INITIALIZER, ApplicationConfig, SecurityContext, isDevMode, provideZonelessChangeDetection } from '@angular/core';
import { PreloadAllModules, provideRouter, withPreloading } from '@angular/router';
import { provideHttpClient, withInterceptors, withXhr } from '@angular/common/http';
import { MARKED_EXTENSIONS, SANITIZE, provideMarkdown } from 'ngx-markdown';

import { routes } from './app.routes';
import { latexMathExtension } from './core/utils/latex-math.helpers';
import { mermaidExtension } from './core/utils/mermaid.helpers';
import { previewInterceptor, previewProviders } from './features/dev-preview/preview-backend';
import { authInterceptor } from './core/interceptors/auth.interceptor';
import { accountLockInterceptor } from './core/interceptors/account-lock.interceptor';
import { extraHttpInterceptors } from './extensions/http-interceptors';
import { ExternalAuthProvider } from './core/auth/external-auth.provider';
import { externalAuthProviders } from './extensions/external-auth.providers';
import { chatSendGateProviders } from './extensions/chat-send-gate.providers';
import { planUpsellProviders } from './extensions/plan-upsell.providers';
import { accessGateProviders } from './extensions/access-gate.providers';
import { integrationTabProviders } from './extensions/integration-tabs.providers';
import { threadAutomationProviders } from './extensions/thread-automations.providers';
import { sampleSpaceInterceptors, sampleSpaceProviders } from './features/learning/sample-space/sample-interceptor';
import { RemoteSyncWakeService } from './features/remote-sync/remote-sync-wake.service';
import { MermaidDiagramOpener } from './features/diagrams/mermaid-to-drawio';

export const appConfig: ApplicationConfig = {
  providers: [
    provideZonelessChangeDetection(),
    // Fetch the lazy route chunks in the background after boot, so the first tap on a nav item
    // does not wait on a chunk download before anything happens (#348).
    provideRouter(routes, withPreloading(PreloadAllModules)),
    provideHttpClient(
      withXhr(),
      withInterceptors([
        ...sampleSpaceInterceptors,
        authInterceptor,
        accountLockInterceptor,
        ...extraHttpInterceptors,
        ...(isDevMode() ? [previewInterceptor] : []),
      ]),
    ),
    provideMarkdown({
      sanitize: { provide: SANITIZE, useValue: SecurityContext.HTML },
      markedExtensions: [
        { provide: MARKED_EXTENSIONS, useFactory: latexMathExtension, multi: true },
        { provide: MARKED_EXTENSIONS, useFactory: mermaidExtension, multi: true },
      ],
    }),
    ...(isDevMode() ? previewProviders : []),
    ...externalAuthProviders,
    ...sampleSpaceProviders,
    ...chatSendGateProviders,
    ...planUpsellProviders,
    ...accessGateProviders,
    ...integrationTabProviders,
    ...threadAutomationProviders,
    {
      provide: APP_INITIALIZER,
      multi: true,
      deps: [ExternalAuthProvider],
      useFactory: (auth: ExternalAuthProvider) => () => auth.configure(),
    },
    {
      // Remote sync: ask this server to sync from the remote when the app is opened or comes
      // back after a while, instead of polling on a clock (ADR 0x033). No-op where it is off.
      provide: APP_INITIALIZER,
      multi: true,
      deps: [RemoteSyncWakeService],
      useFactory: (wake: RemoteSyncWakeService) => () => wake.start(),
    },
    {
      // "Edit" on drawn Mermaid diagrams opens them as draw.io diagrams, where there is an editor (ADR 0x049).
      provide: APP_INITIALIZER,
      multi: true,
      deps: [MermaidDiagramOpener],
      useFactory: (opener: MermaidDiagramOpener) => () => opener.start(),
    },
  ],
};
