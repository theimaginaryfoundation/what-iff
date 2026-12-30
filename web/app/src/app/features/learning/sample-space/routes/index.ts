import { EDITION_SAMPLE_ROUTES } from '../../../../extensions/learning-samples';
import type { SampleRoute } from '../sample-route';
import { ACCOUNT_ROUTES } from './account';
import { FILE_ROUTES } from './files';
import { FOLDER_ROUTES } from './folders';
import { MEMORY_ROUTES } from './memory';
import { PERSONALITY_ROUTES } from './personalities';
import { SEARCH_ROUTES } from './search';
import { THREAD_ROUTES } from './threads';
import { WORK_ROUTES } from './work';

/** Every call the sample space answers. The first match wins, so a build's own answers come first. */
export const SAMPLE_ROUTES: readonly SampleRoute[] = [
  ...EDITION_SAMPLE_ROUTES,
  ...ACCOUNT_ROUTES,
  ...FILE_ROUTES,
  ...PERSONALITY_ROUTES,
  ...THREAD_ROUTES,
  ...FOLDER_ROUTES,
  ...MEMORY_ROUTES,
  ...WORK_ROUTES,
  ...SEARCH_ROUTES,
];
