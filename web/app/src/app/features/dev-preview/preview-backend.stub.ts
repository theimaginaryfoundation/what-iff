import { HttpInterceptorFn } from '@angular/common/http';
import { Provider } from '@angular/core';

/**
 * What `preview-backend.ts` is replaced with in production and Docker builds (`fileReplacements` in
 * angular.json), so the sample data and stand-in API never reach the shipped bundle. Keep the
 * exports in step with `preview-backend.ts`.
 */
export const isUiPreview = (): boolean => false;
export const startUiPreview = (): void => undefined;
export const previewInterceptor: HttpInterceptorFn = (req, next) => next(req);
export const previewProviders: Provider[] = [];
