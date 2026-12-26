import type { SchedulerServiceTaskScheduleDefinitionConfig } from '@backstage/backend-plugin-api';

export interface Config {
  a2p: {
    /** The address of a2p, without a path of its API. Only https: with http nothing is read. */
    baseUrl: string;
    /** The file with the token of a reader (`a2p reader create`). It is read at each run. */
    tokenFile: string;
    /** When the catalog of a2p is read. Every minute, for 30 seconds at most, when it is absent. */
    schedule?: SchedulerServiceTaskScheduleDefinitionConfig;
  };
}
