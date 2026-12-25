import { isolateStorage } from './app/features/learning/sample-space/visit';
import { bootstrapApplication } from '@angular/platform-browser';
import { appConfig } from './app/app.config';
import { App } from './app/app';
import { ThemeService } from './app/core/services/theme.service';
import { TextSizeService } from './app/core/services/text-size.service';

// Before anything reads or writes the browser's storage.
isolateStorage();
ThemeService.initializeThemeEarly();
TextSizeService.initializeEarly();

bootstrapApplication(App, appConfig).catch(err => console.error(err));
