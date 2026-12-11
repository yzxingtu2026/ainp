import { defineAdminApp } from '../../src/composition';
import { workflowPages } from '../../src/composition/workflow-pages';
import { adminApplication as orders } from '../downstream-admin/application';
import { workflowNodes } from './nodes';

export const adminApplication = defineAdminApp({
  ...orders,
  modules: [...orders.modules, 'workflow'],
  pages: [...orders.pages, ...workflowPages],
  workflowNodes
});
