<script setup lang="ts">
import { useAssistantPersonalization } from '@/composables/use-assistant-personalization';
import { computed, onMounted, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import type { FormInst } from 'naive-ui';
import StatusTag from '@/components/common/status-tag.vue';
import {
  bindAttachment,
  fetchAuthSessions,
  fetchMCPConnectionInfo,
  fetchMCPGrants,
  fetchSelfProfile,
  fetchUserPreferences,
  revokeAuthSession,
  revokeMCPGrants,
  unbindAttachment,
  updateSelfProfile,
  updateSelfPassword,
  updateUserPreferences
} from '@/service/api';
import { useAuthStore } from '@/store/modules/auth';
import { useAttachmentAvatar } from '@/hooks/business/agent-avatar';
import { ATTACHMENT_RESOURCE_TYPES } from '@/constants/attachment';
import { REG_PWD } from '@/constants/reg';
import { formatDateTime } from '@/utils/datetime';
import { getAdminApplication, resolveProfileTabId, shouldReplaceProfileTabQuery } from '@/composition';
import ProfileExtensionHost from './profile-extension-host.vue';

defineOptions({ name: 'SystemProfile' });

const route = useRoute();
const router = useRouter();
const authStore = useAuthStore();
const profileExtensions = getAdminApplication().profileExtensions;
const tab = ref(resolveProfileTabId(route.query.tab, profileExtensions));
const loading = ref(false);
const saving = ref(false);
const passwordSaving = ref(false);
const profile = ref<Api.Profile.SelfProfile | null>(null);
const definition = ref<Api.Setting.Definition | null>(null);
const sessions = ref<Api.Auth.Session[]>([]);
const mcpConnection = ref<Api.Profile.MCPConnectionInfo | null>(null);
const mcpGrants = ref<Api.Profile.MCPGrant[]>([]);
const displayName = ref('');
const passwordFormRef = ref<FormInst | null>(null);
const passwordForm = reactive({ current_password: '', new_password: '', confirm_password: '' });
const avatarAttachmentId = ref<string | null>(null);
const avatarPickerVisible = ref(false);
const { url: avatarUrl, status: avatarStatus } = useAttachmentAvatar(avatarAttachmentId);
const values = reactive<Record<string, any>>({});

const address = computed(() => {
  const override = String(values.preferred_address_override || '').trim();
  return override
    ? { value: override, source: '手动设置' }
    : {
        value: profile.value?.effective_address || '-',
        source: profile.value?.address_source === 'memory_profile' ? '记忆画像' : '基本资料'
      };
});

const mcpJSONConfig = computed(() =>
  JSON.stringify(
    {
      mcpServers: {
        ainp: {
          type: 'streamable-http',
          url: mcpConnection.value?.url || ''
        }
      }
    },
    null,
    2
  )
);

watch(
  () => route.query.tab,
  requested => {
    const resolved = resolveProfileTabId(requested, profileExtensions);
    if (tab.value !== resolved) tab.value = resolved;
    if (shouldReplaceProfileTabQuery(requested, resolved)) {
      void router.replace({ query: { ...route.query, tab: resolved } });
    }
  },
  { immediate: true }
);
watch(tab, value => {
  if (route.query.tab !== value) void router.replace({ query: { ...route.query, tab: value } });
});

async function load() {
  loading.value = true;
  try {
    const [profileResult, preferenceResult, sessionResult, mcpResult, grantResult] = await Promise.all([
      fetchSelfProfile(),
      fetchUserPreferences(),
      fetchAuthSessions(),
      fetchMCPConnectionInfo(),
      fetchMCPGrants()
    ]);
    if (!profileResult.error && profileResult.data) {
      profile.value = profileResult.data;
      displayName.value = profileResult.data.display_name;
      avatarAttachmentId.value = profileResult.data.avatar_attachment_id || null;
    }
    if (!preferenceResult.error && preferenceResult.data) {
      definition.value = preferenceResult.data;
      Object.assign(values, preferenceResult.data.values);
    }
    if (!sessionResult.error && sessionResult.data) sessions.value = sessionResult.data.sessions || [];
    if (!mcpResult.error && mcpResult.data) mcpConnection.value = mcpResult.data;
    if (!grantResult.error && grantResult.data) mcpGrants.value = grantResult.data;
  } finally {
    loading.value = false;
  }
}

async function revokeSession(session: Api.Auth.Session) {
  if (session.is_current) return;
  const { error } = await revokeAuthSession(session.id);
  if (!error) {
    sessions.value = sessions.value.filter(item => item.id !== session.id);
    window.$message?.success('会话已撤销');
  }
}

async function saveBasic() {
  if (!displayName.value.trim()) return window.$message?.error('显示名称不能为空');
  if (!profile.value) return;
  const previousAvatarId = profile.value.avatar_attachment_id || null;
  const nextAvatarId = avatarAttachmentId.value;
  saving.value = true;
  try {
    if (nextAvatarId && nextAvatarId !== previousAvatarId) {
      const link = await bindAttachment({
        attachment_id: nextAvatarId,
        resource_type: ATTACHMENT_RESOURCE_TYPES.accountProfile,
        resource_id: profile.value.id,
        field: 'avatar'
      });
      if (link.error) {
        return;
      }
    }
    const { data, error } = await updateSelfProfile({
      display_name: displayName.value.trim(),
      avatar_attachment_id: nextAvatarId || ''
    });
    if (error || !data) {
      if (nextAvatarId && nextAvatarId !== previousAvatarId) {
        await unbindAttachment({
          attachment_id: nextAvatarId,
          resource_type: ATTACHMENT_RESOURCE_TYPES.accountProfile,
          resource_id: profile.value.id,
          field: 'avatar'
        });
      }
      return;
    }
    if (previousAvatarId && previousAvatarId !== nextAvatarId) {
      await unbindAttachment({
        attachment_id: previousAvatarId,
        resource_type: ATTACHMENT_RESOURCE_TYPES.accountProfile,
        resource_id: profile.value.id,
        field: 'avatar'
      });
    }
    profile.value = data;
    avatarAttachmentId.value = data.avatar_attachment_id || null;
    authStore.userInfo.userName = data.display_name || data.username;
    authStore.userInfo.avatarAttachmentId = avatarAttachmentId.value;
    window.$message?.success('个人资料已保存');
  } finally {
    saving.value = false;
  }
}

function pickAvatar(items: Api.Attachment.Item[]) {
  const selected = items[0];
  if (!selected) return;
  if (!selected.content_type.toLowerCase().startsWith('image/')) {
    window.$message?.warning('只能选择图片附件作为头像');
    return;
  }
  avatarAttachmentId.value = selected.id;
}

async function savePassword() {
  await passwordFormRef.value?.validate();
  passwordSaving.value = true;
  try {
    const { error } = await updateSelfPassword({
      current_password: passwordForm.current_password,
      new_password: passwordForm.new_password
    });
    if (error) return;
    passwordForm.current_password = '';
    passwordForm.new_password = '';
    passwordForm.confirm_password = '';
    window.$message?.success('密码已修改，请重新登录');
    await authStore.resetStore();
  } finally {
    passwordSaving.value = false;
  }
}

async function savePreferences() {
  if (!definition.value) return;
  saving.value = true;
  try {
    const { data, error } = await updateUserPreferences(definition.value.revision, { ...values });
    if (!error && data) {
      useAssistantPersonalization().reset();
      definition.value = data;
      Object.assign(values, data.values);
      window.$message?.success('对话偏好已保存');
    }
  } finally {
    saving.value = false;
  }
}

async function copyMCPURL() {
  if (!mcpConnection.value?.url) return;
  await navigator.clipboard.writeText(mcpConnection.value.url);
  window.$message?.success('MCP 地址已复制');
}

async function copyMCPJSON() {
  if (!mcpConnection.value?.url) return;
  await navigator.clipboard.writeText(mcpJSONConfig.value);
  window.$message?.success('MCP JSON 配置已复制');
}

async function revokeMCPGrant(grant: Api.Profile.MCPGrant) {
  const { error } = await revokeMCPGrants({ grant_id: grant.id });
  if (!error) {
    grant.status = 'revoked';
    window.$message?.success('MCP 授权已撤销');
  }
}

async function revokeMCPClient(grant: Api.Profile.MCPGrant) {
  const { error } = await revokeMCPGrants({ client_id: grant.client_id });
  if (!error) {
    mcpGrants.value.forEach(item => {
      if (item.client_id === grant.client_id && item.status === 'active') item.status = 'revoked';
    });
    window.$message?.success('该客户端的 MCP 授权已全部撤销');
  }
}

async function revokeAllMCPGrants() {
  const { error } = await revokeMCPGrants({ all: true });
  if (!error) {
    mcpGrants.value.forEach(item => {
      if (item.status === 'active') item.status = 'revoked';
    });
    window.$message?.success('全部 MCP 授权已撤销');
  }
}

function scopeLabel(scope: string) {
  return (
    ({ 'actions:read': '读取', 'actions:write': '写入', 'actions:sensitive': '敏感' } as Record<string, string>)[
      scope
    ] || scope
  );
}

const optionMap: Record<string, Array<{ label: string; value: string }>> = {
  timezone: ['Asia/Shanghai', 'UTC', 'America/New_York'].map(value => ({ label: value, value })),
  locale: [
    { label: '简体中文', value: 'zh-CN' },
    { label: 'English', value: 'en-US' }
  ],
  response_style: [
    { label: '简洁', value: 'concise' },
    { label: '标准', value: 'standard' },
    { label: '详细', value: 'detailed' }
  ],
  date_format: ['YYYY-MM-DD', 'YYYY/MM/DD', 'DD/MM/YYYY'].map(value => ({ label: value, value })),
  time_format: [
    { label: '24 小时', value: '24h' },
    { label: '12 小时', value: '12h' }
  ],
  tool_permission_mode: [
    { label: '每次询问', value: 'ask' },
    { label: '自动审批', value: 'auto' },
    { label: '完全访问', value: 'full' }
  ]
};

onMounted(load);
</script>

<template>
  <NSpin :show="loading">
    <NCard title="个人主页" :bordered="false" class="min-h-500px">
      <NTabs v-model:value="tab" type="line" animated>
        <NTabPane name="basic" tab="基本资料">
          <NForm class="max-w-680px" label-placement="top">
            <NFormItem label="头像">
              <div class="profile-avatar-editor">
                <div class="profile-avatar-preview" role="img" :aria-label="`${displayName || '当前用户'}的头像`">
                  <img v-if="avatarUrl" :src="avatarUrl" :alt="displayName" />
                  <NSpin v-else-if="avatarStatus === 'loading'" :size="20" />
                  <SvgIcon v-else icon="mdi:account" />
                </div>
                <NSpace>
                  <NButton secondary @click="avatarPickerVisible = true">
                    <template #icon><SvgIcon icon="mdi:camera-outline" /></template>
                    更换头像
                  </NButton>
                  <NButton v-if="avatarAttachmentId" quaternary type="error" @click="avatarAttachmentId = null">
                    移除头像
                  </NButton>
                </NSpace>
              </div>
            </NFormItem>
            <NFormItem label="显示名称" required>
              <NInput v-model:value="displayName" maxlength="128" show-count />
            </NFormItem>
            <NFormItem label="用户名"><NInput :value="profile?.username" disabled /></NFormItem>
            <NFormItem label="组织 / 部门">
              <NInput :value="[profile?.org_id, profile?.dept_id].filter(Boolean).join(' / ') || '未设置'" disabled />
            </NFormItem>
            <NFormItem label="角色">
              <NSpace>
                <NTag v-for="role in profile?.roles || []" :key="role.code">{{ role.name }}</NTag>
              </NSpace>
            </NFormItem>
            <NButton type="primary" :loading="saving" @click="saveBasic">保存基本资料</NButton>
          </NForm>
        </NTabPane>

        <NTabPane name="preferences" tab="对话偏好">
          <NForm class="max-w-680px" label-placement="top">
            <NFormItem label="AI 称呼我的方式" feedback="可留空；留空后依次使用记忆画像、显示名称和用户名">
              <NInput v-model:value="values.preferred_address_override" maxlength="64" clearable />
            </NFormItem>
            <NFormItem label="语言"><AppSelect v-model:value="values.locale" :options="optionMap.locale" /></NFormItem>
            <NFormItem label="时区">
              <AppSelect v-model:value="values.timezone" filterable :options="optionMap.timezone" />
            </NFormItem>
            <NFormItem label="回答风格">
              <AppSelect v-model:value="values.response_style" :options="optionMap.response_style" />
            </NFormItem>
            <NFormItem label="工具权限" feedback="AI 助手执行工具操作时的确认策略，对所有会话生效">
              <AppSelect v-model:value="values.tool_permission_mode" :options="optionMap.tool_permission_mode" />
            </NFormItem>
            <div class="grid gap-16px sm:grid-cols-2">
              <NFormItem label="日期格式">
                <AppSelect v-model:value="values.date_format" :options="optionMap.date_format" />
              </NFormItem>
              <NFormItem label="时间格式">
                <AppSelect v-model:value="values.time_format" :options="optionMap.time_format" />
              </NFormItem>
            </div>
            <NButton type="primary" :loading="saving" @click="savePreferences">保存对话偏好</NButton>
          </NForm>
        </NTabPane>

        <NTabPane name="memory" :tab="$t('page.memoryWorkbench.privacy')">
          <NSpace vertical size="large" class="max-w-680px">
            <NCard size="small" :title="$t('page.memoryWorkbench.currentName')">
              <NText strong>{{ address.value }}</NText>
              <StatusTag kind="neutral" class="ml-12px" :label="address.source" />
            </NCard>
            <NCard size="small" :title="$t('page.memoryWorkbench.profileAddress')">{{ profile?.memory_preferred_address || $t('page.memoryWorkbench.noProfile') }}</NCard>
            <div class="flex items-center gap-10px">
              <NSwitch v-model:value="values.auto_memory_enabled" size="small" :aria-label="$t('page.memoryWorkbench.auto')" />
              <NText>{{ $t('page.memoryWorkbench.auto') }}</NText>
            </div>
            <div class="flex items-center gap-10px">
              <NSwitch v-model:value="values.history_reference_enabled" size="small" :aria-label="$t('page.memoryWorkbench.history')" />
              <NText>{{ $t('page.memoryWorkbench.history') }}</NText>
            </div>
            <NSpace>
              <NButton type="primary" :loading="saving" @click="savePreferences">{{ $t('page.memoryWorkbench.savePrivacy') }}</NButton>
              <NButton @click="router.push({ path: '/profile/memory', query: { from: 'profile' } })">{{ $t('page.memoryWorkbench.manage') }}</NButton>
            </NSpace>
          </NSpace>
        </NTabPane>

        <NTabPane name="mcp" tab="MCP 连接">
          <div class="max-w-760px">
            <NAlert type="info" title="连接桌面 Agent" class="mb-20px">
              AINP 使用远程 Streamable HTTP 与浏览器 OAuth 授权。客户端保存连接后会打开 AINP 授权页，无需手动填写 Token
              或请求头。
            </NAlert>

            <NDescriptions label-placement="left" :column="1" bordered>
              <NDescriptionsItem label="名称">{{ mcpConnection?.name || 'AINP' }}</NDescriptionsItem>
              <NDescriptionsItem label="类型">流式 HTTP</NDescriptionsItem>
              <NDescriptionsItem label="URL">
                <div class="flex items-center gap-10px">
                  <NInput :value="mcpConnection?.url || ''" readonly />
                  <NButton type="primary" secondary :disabled="!mcpConnection?.url" @click="copyMCPURL">
                    复制地址
                  </NButton>
                </div>
              </NDescriptionsItem>
              <NDescriptionsItem label="Bearer 令牌环境变量">留空</NDescriptionsItem>
              <NDescriptionsItem label="标头 / 环境变量标头">留空</NDescriptionsItem>
            </NDescriptions>

            <NDivider title-placement="left">在 Codex 中连接</NDivider>
            <ol class="m-0 pl-22px leading-30px">
              <li>打开“插件”，切换到“MCP”，选择“连接至自定义 MCP”。</li>
              <li>名称填写 AINP，类型选择“流式 HTTP”。</li>
              <li>粘贴上方 URL，其余认证字段保持为空，然后保存。</li>
              <li>在浏览器授权页确认账号、租户和所需权限范围。</li>
            </ol>

            <NDivider title-placement="left">JSON 配置</NDivider>
            <NAlert type="default" class="mb-12px">
              AINP 使用 Streamable HTTP，不是旧版 SSE。适用于识别
              <NCode code="type: streamable-http" language="text" />
              的客户端；若客户端使用
              <NCode code="type: http" language="text" />
              等私有枚举，请按其文档调整 type，URL 始终使用上方的 /mcp 地址。
            </NAlert>
            <div class="border border-#e5e7eb bg-#f8fafc p-16px">
              <div class="mb-12px flex items-center justify-between gap-12px">
                <NText strong>mcp.json</NText>
                <NButton type="primary" secondary :disabled="!mcpConnection?.url" @click="copyMCPJSON">
                  复制 JSON
                </NButton>
              </div>
              <NCode :code="mcpJSONConfig" language="json" word-wrap />
            </div>

            <NDivider title-placement="left">授权范围</NDivider>
            <NSpace vertical :size="10">
              <div>
                <StatusTag kind="success" class="mr-10px" label="读取" />
                查看当前账号有权访问的数据，默认启用。
              </div>
              <div>
                <StatusTag kind="warning" class="mr-10px" label="写入" />
                创建或编辑有权管理的数据，需要主动勾选。
              </div>
              <div>
                <StatusTag kind="danger" class="mr-10px" label="敏感" />
                允许发起外部调用、费用或删除操作，执行时仍需逐次确认。
              </div>
            </NSpace>

            <NDivider title-placement="left">已授权客户端</NDivider>
            <div class="mb-12px flex justify-end">
              <NButton
                size="small"
                type="error"
                ghost
                :disabled="!mcpGrants.some(item => item.status === 'active')"
                @click="revokeAllMCPGrants"
              >
                撤销全部
              </NButton>
            </div>
            <NList bordered>
              <NListItem v-for="grant in mcpGrants" :key="grant.id">
                <NThing
                  :title="grant.client_name || grant.client_id"
                  :description="`最近使用：${grant.last_used_at ? formatDateTime(grant.last_used_at) : '尚未使用'} · 到期：${formatDateTime(grant.expires_at)}`"
                >
                  <template #footer>
                    <NSpace size="small">
                      <StatusTag
                        v-for="scope in grant.scopes"
                        :key="scope"
                        :kind="scope === 'actions:sensitive' ? 'danger' : scope === 'actions:write' ? 'warning' : 'success'"
                        :label="scopeLabel(scope)"
                      />
                      <StatusTag
                        :kind="grant.status === 'active' ? 'success' : 'neutral'"
                        :label="grant.status === 'active' ? '有效' : grant.status === 'revoked' ? '已撤销' : '已过期'"
                      />
                    </NSpace>
                  </template>
                </NThing>
                <template #suffix>
                  <NSpace v-if="grant.status === 'active'" size="small">
                    <NButton size="small" type="error" ghost @click="revokeMCPGrant(grant)">撤销本次</NButton>
                    <NButton size="small" type="error" ghost @click="revokeMCPClient(grant)">撤销该客户端全部</NButton>
                  </NSpace>
                </template>
              </NListItem>
              <NEmpty v-if="mcpGrants.length === 0" description="暂无 MCP 授权" class="py-24px" />
            </NList>
          </div>
        </NTabPane>

        <NTabPane name="security" tab="账号安全">
          <NSpace vertical size="large">
            <div class="max-w-560px">
              <div class="mb-12px text-16px font-medium">修改密码</div>
              <NAlert type="info" class="mb-16px">
                修改成功后，当前账号的全部登录会话都会失效，需要使用新密码重新登录。
              </NAlert>
              <NForm ref="passwordFormRef" :model="passwordForm" label-placement="top">
                <NFormItem
                  label="当前密码"
                  path="current_password"
                  :rule="{ required: true, message: '请输入当前密码' }"
                >
                  <NInput
                    v-model:value="passwordForm.current_password"
                    type="password"
                    show-password-on="click"
                    autocomplete="current-password"
                  />
                </NFormItem>
                <NFormItem
                  label="新密码"
                  path="new_password"
                  :rule="{ required: true, pattern: REG_PWD, message: '密码需为 8–72 位，并同时包含字母和数字' }"
                >
                  <NInput
                    v-model:value="passwordForm.new_password"
                    type="password"
                    show-password-on="click"
                    autocomplete="new-password"
                  />
                </NFormItem>
                <NFormItem
                  label="确认新密码"
                  path="confirm_password"
                  :rule="{
                    required: true,
                    validator: (_rule, value: string) => value === passwordForm.new_password,
                    message: '两次输入的新密码不一致'
                  }"
                >
                  <NInput
                    v-model:value="passwordForm.confirm_password"
                    type="password"
                    show-password-on="click"
                    autocomplete="new-password"
                    @keyup.enter="savePassword"
                  />
                </NFormItem>
                <NButton type="primary" :loading="passwordSaving" @click="savePassword">修改密码</NButton>
              </NForm>
            </div>
            <NDivider />
            <NList bordered>
              <template #header>登录会话</template>
              <NListItem v-for="session in sessions" :key="session.id">
                <NThing
                  :title="session.device_summary || session.client || '未知设备'"
                  :description="`最近活动：${formatDateTime(session.last_seen_at)}`"
                />
                <template #suffix>
                  <StatusTag v-if="session.is_current" kind="success" label="当前会话" />
                  <NButton v-else size="small" type="error" ghost @click="revokeSession(session)">撤销</NButton>
                </template>
              </NListItem>
              <NEmpty v-if="sessions.length === 0" description="暂无活动会话" class="py-24px" />
            </NList>
          </NSpace>
        </NTabPane>

        <NTabPane
          v-for="extension in profileExtensions"
          :key="extension.id"
          :name="extension.id"
          :tab="extension.labelKey ? $t(extension.labelKey) : extension.label"
        >
          <ProfileExtensionHost :registration="extension" />
        </NTabPane>
      </NTabs>
      <AttachmentPicker
        v-model:show="avatarPickerVisible"
        :multiple="false"
        :max-count="1"
        :selected-ids="avatarAttachmentId ? [avatarAttachmentId] : []"
        @confirm="pickAvatar"
      />
    </NCard>
  </NSpin>
</template>

<style scoped>
.profile-avatar-editor {
  display: flex;
  align-items: center;
  gap: 16px;
}

.profile-avatar-preview {
  width: 72px;
  height: 72px;
  flex: none;
  display: grid;
  place-items: center;
  overflow: hidden;
  border: 1px solid rgba(127, 127, 127, 0.18);
  border-radius: 50%;
  background: rgba(127, 127, 127, 0.08);
  color: rgba(127, 127, 127, 0.9);
  font-size: 32px;
}

.profile-avatar-preview img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

@media (max-width: 480px) {
  .profile-avatar-editor {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
