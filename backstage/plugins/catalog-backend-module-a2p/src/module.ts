import { coreServices, createBackendModule, readSchedulerServiceTaskScheduleDefinitionFromConfig } from '@backstage/backend-plugin-api';
import { catalogProcessingExtensionPoint } from '@backstage/plugin-catalog-node';
import { A2pEntityProvider } from './provider';

export const catalogModuleA2p = createBackendModule({
  pluginId: 'catalog',
  moduleId: 'a2p',
  register(reg) {
    reg.registerInit({
      deps: {
        catalog: catalogProcessingExtensionPoint,
        config: coreServices.rootConfig,
        logger: coreServices.logger,
        scheduler: coreServices.scheduler,
      },
      async init({ catalog, config, logger, scheduler }) {
        const a2p = config.getConfig('a2p');
        const schedule = a2p.getOptionalConfig('schedule');
        catalog.addEntityProvider(
          new A2pEntityProvider({
            baseUrl: a2p.getString('baseUrl'),
            tokenFile: a2p.getString('tokenFile'),
            logger,
            runner: scheduler.createScheduledTaskRunner(
              schedule
                ? readSchedulerServiceTaskScheduleDefinitionFromConfig(schedule)
                : { frequency: { minutes: 1 }, timeout: { seconds: 30 } },
            ),
          }),
        );
      },
    });
  },
});
