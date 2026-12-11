export const executionPolicy: Api.Setting.Definition = {
  key: 'workflow.execution_policy',
  category_key: 'workflow',
  title: '节点执行策略',
  order: 0,
  schema_version: 1,
  revision: 0,
  source: 'default',
  values: {},
  fields: [
    { key: 'allow_write', type: 'boolean', label: '允许工作流执行写入/更新动作', required: true, default: true },
    {
      key: 'allow_destructive',
      type: 'boolean',
      label: '允许工作流执行删除类动作',
      required: false,
      default: false,
      visible_when: { field: 'allow_write', eq: true }
    }
  ]
};
