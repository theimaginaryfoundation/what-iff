import type { SampleRoute } from '../sample-route';
import { CONNECTOR_ROUTES } from './connectors';
import { JOB_ROUTES } from './jobs';
import { RELAY_ROUTES } from './relays';
import { SKILL_ROUTES } from './skills';
import { TOOL_ROUTES } from './tools';

export const WORK_ROUTES: readonly SampleRoute[] = [...JOB_ROUTES, ...SKILL_ROUTES, ...CONNECTOR_ROUTES, ...RELAY_ROUTES, ...TOOL_ROUTES];
