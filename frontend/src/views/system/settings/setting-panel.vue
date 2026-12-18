<script setup lang="tsx">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue';
import type { FormInst, FormRules } from 'naive-ui';
import { adminApplication } from '@admin-application';
import { $t } from '@/locales';
import { SYSTEM_ACTIONS } from '@/constants/system';
import { ATTACHMENT_RESOURCE_TYPES } from '@/constants/attachment';
import RemoteSelect from '@/components/common/remote-select.vue';
import MarkdownEditor from '@/components/common/markdown-editor.vue';
import {
  fetchNavigationIndexStatus,
  fetchToolIndexStatus,
  rebuildNavigationIndex,
  rebuildToolIndex,
  resetSetting,
  updateSetting,
  updateSettingSecret,
  bindAttachment,
  unbindAttachment
} from '@/service/api';
import { useAuthStore } from '@/store/modules/auth';
import { useBrandStore, BRAND_SETTING_KEY } from '@/store/modules/brand';
import { buildSettingUpdatePayload } from './secret-state';

defineOptions({ name: 'SettingPanel' });

const props = defineProps<{ definition: Api.Setting.Definition }>();
const emit = defineEmits<{ saved: [] }>();

const authStore = useAuthStore();
const brandStore = useBrandStore();
const saving = ref(false);
const formRef = ref<FormInst | null>(null);
const formModel = reactive<Record<string, unknown>>({});
const baseline = ref<Record<string, unknown>>({});
const secretInputs = reactive<Record<string, string>>({});
const clearedSecretFields = reactive(new Set<string>());
const semanticIndexStatus = ref<Api.Setting.NavigationIndexStatus | null>(null);
const indexStatusLoading = ref(false);
const rebuildingIndex = ref(false);
let indexPollTimer: ReturnType<typeof setTimeout> | undefined;
let indexRequestSequence = 0;
const brandPickerShow = ref(false);
const selectedBrandLogo = ref<Api.Attachment.Item | null>(null);
const originalBrandLogoId = ref('');

const isNavigationSearchSetting = computed(() => props.definition.key === 'ai.navigation_search');
const isToolSearchSetting = computed(() => props.definition.key === 'ai.tool_search');
const isSemanticSearchSetting = computed(() => isNavigationSearchSetting.value || isToolSearchSetting.value);
const isBrandSetting = computed(() => props.definition.key === BRAND_SETTING_KEY);
const indexTranslationKey = computed(() =>
  isToolSearchSetting.value ? 'page.setting.toolIndex' : 'page.setting.navigationIndex'
);
const navigationStateType = computed(() => {
  const state = semanticIndexStatus.value?.state;
  if (state === 'ready') return 'success';
  if (state === 'failed') return 'error';
  if (state === 'pending' || state === 'degraded') return 'warning';
  return 'default';
});

function can(permission: string) {
  return authStore.userInfo.buttons.includes(permission) || authStore.userInfo.buttons.includes('*');
}

function clearIndexPoll() {
  if (indexPollTimer) clearTimeout(indexPollTimer);
  indexPollTimer = undefined;
}

async function loadNavigationIndexStatus(scheduleNext = true) {
  clearIndexPoll();
  if (!isSemanticSearchSetting.value) {
    semanticIndexStatus.value = null;
    return;
  }
  const sequence = ++indexRequestSequence;
  indexStatusLoading.value = true;
  try {
    const request = isToolSearchSetting.value ? fetchToolIndexStatus : fetchNavigationIndexStatus;
    const { data, error } = await request();
    if (sequence !== indexRequestSequence || error || !data) return;
    semanticIndexStatus.value = data;
    if (scheduleNext && data.state === 'pending') indexPollTimer = setTimeout(loadNavigationIndexStatus, 2000);
  } finally {
    if (sequence === indexRequestSequence) indexStatusLoading.value = false;
  }
}

async function handleRebuildNavigationIndex() {
  if (!can(SYSTEM_ACTIONS.settingUpdate)) return;
  rebuildingIndex.value = true;
  try {
    const request = isToolSearchSetting.value ? rebuildToolIndex : rebuildNavigationIndex;
    const { data, error } = await request();
    if (!error && data) {
      semanticIndexStatus.value = data;
      window.$message?.success($t(`${indexTranslationKey.value}.rebuildQueued`));
      loadNavigationIndexStatus();
    }
  } finally {
    rebuildingIndex.value = false;
  }
}

const isDirty = computed(() =>
  props.definition.fields.some(field => {
    if (field.type === 'secret') return Boolean(secretInputs[field.key]) || clearedSecretFields.has(field.key);
    return !isSameValue(formModel[field.key], baseline.value[field.key]);
  })
);

const showSave = computed(() => isDirty.value && can(SYSTEM_ACTIONS.settingUpdate));
const showReset = computed(() => (props.definition.source === 'tenant' || isDirty.value) && can(SYSTEM_ACTIONS.settingReset));

const formRules = computed<FormRules>(() => {
  const rules: FormRules = {};
  props.definition.fields.forEach(field => {
    if (!field.required || !isFieldVisible(field.key)) return;
    rules[field.key] = [
      {
        required: true,
        trigger: ['blur', 'change'],
        message: $t('page.setting.required'),
        validator: (_rule, value) => {
          if (field.type === 'secret') return field.secret_configured || Boolean(secretInputs[field.key]);
          if (field.type === 'boolean') return true;
          if (field.type === 'multi_select') return Array.isArray(value) && value.length > 0;
          return !(value === null || value === undefined || value === '');
        }
      }
    ];
  });
  return rules;
});

function valuesEqual(left: unknown, right: unknown) {
  return JSON.stringify(normalizeValue(left)) === JSON.stringify(normalizeValue(right));
}

function resolveFieldValue(fieldKey: string) {
  if (Object.prototype.hasOwnProperty.call(formModel, fieldKey)) {
    return formModel[fieldKey];
  }
  const field = props.definition.fields.find(item => item.key === fieldKey);
  return field?.default ?? null;
}

const memoryControls = new Set(['enabled', 'disable_auto_learning', 'agent_specific_scope', 'disable_experience', 'disable_history_reference', 'extraction_model_alias', 'consolidation_model_alias']);

function isFieldVisible(fieldKey: string, visiting: Set<string> = new Set()): boolean {
  const field = props.definition.fields.find(item => item.key === fieldKey);
  if (!field) return false;
  if (props.definition.key === 'ai.memory_policy' && !memoryControls.has(fieldKey)) return false;
  const when = field.visible_when;
  if (!when) return true;
  if (visiting.has(fieldKey)) return false;
  visiting.add(fieldKey);
  if (!isFieldVisible(when.field, visiting)) return false;
  const actual = resolveFieldValue(when.field);
  if (when.eq !== undefined) {
    return valuesEqual(actual, when.eq);
  }
  if (Array.isArray(when.in) && when.in.length > 0) {
    return when.in.some(candidate => valuesEqual(actual, candidate));
  }
  return false;
}

function isSameValue(left: unknown, right: unknown) {
  return JSON.stringify(normalizeValue(left)) === JSON.stringify(normalizeValue(right));
}

function normalizeValue(value: unknown) {
  if (Array.isArray(value)) return [...value].map(String).sort();
  return value ?? null;
}

function cloneValues(values: Record<string, unknown>) {
  return JSON.parse(JSON.stringify(values)) as Record<string, unknown>;
}

function snapshotValues(definition: Api.Setting.Definition) {
  const values: Record<string, unknown> = {};
  definition.fields.forEach(field => {
    if (field.type === 'secret') return;
    const value = definition.values[field.key];
    values[field.key] = value === undefined ? field.default : value;
  });
  return values;
}

function applyDefinition(definition: Api.Setting.Definition) {
  Object.keys(formModel).forEach(key => Reflect.deleteProperty(formModel, key));
  Object.keys(secretInputs).forEach(key => Reflect.deleteProperty(secretInputs, key));
  clearedSecretFields.clear();
  const values = snapshotValues(definition);
  if (definition.key === BRAND_SETTING_KEY && !String(values.name || '').trim())
    values.name = adminApplication.brand.name;
  baseline.value = cloneValues(values);
  Object.assign(formModel, cloneValues(values));
  if (definition.key === BRAND_SETTING_KEY) {
    originalBrandLogoId.value = String(values.logo_attachment_id || '');
    selectedBrandLogo.value = null;
  }
}

function handleBrandLogoPicked(items: Api.Attachment.Item[]) {
  selectedBrandLogo.value = items[0] || null;
  formModel.logo_attachment_id = selectedBrandLogo.value?.id || '';
  brandPickerShow.value = false;
}

function clearBrandLogo() {
  selectedBrandLogo.value = null;
  formModel.logo_attachment_id = '';
}

async function handleSave() {
  if (!can(SYSTEM_ACTIONS.settingUpdate)) return;
  await formRef.value?.validate();
  saving.value = true;
  const nextLogoId = isBrandSetting.value ? String(formModel.logo_attachment_id || '') : '';
  let boundNewLogo = false;
  try {
    if (isBrandSetting.value && nextLogoId && nextLogoId !== originalBrandLogoId.value) {
      const { error } = await bindAttachment({
        attachment_id: nextLogoId,
        resource_type: ATTACHMENT_RESOURCE_TYPES.tenantBrand,
        resource_id: authStore.userInfo.tenantId,
        field: 'logo'
      });
      if (error) return;
      boundNewLogo = true;
    }
    const payload = buildSettingUpdatePayload(props.definition, formModel, secretInputs, clearedSecretFields);
    const request = payload.hasSecretFields
      ? updateSettingSecret(
          props.definition.key,
          props.definition.revision,
          payload.values,
          payload.secrets,
          payload.clearSecretFields
        )
      : updateSetting(props.definition.key, props.definition.revision, payload.values);
    const { data, error } = await request;
    if (!error && data) {
      if (isBrandSetting.value) {
        if (originalBrandLogoId.value && originalBrandLogoId.value !== nextLogoId) {
          await unbindAttachment({
            attachment_id: originalBrandLogoId.value,
            resource_type: ATTACHMENT_RESOURCE_TYPES.tenantBrand,
            resource_id: authStore.userInfo.tenantId,
            field: 'logo'
          });
        }
        await brandStore.apply(data.values);
      }
      window.$message?.success($t('common.updateSuccess'));
      emit('saved');
    } else if (boundNewLogo) {
      await unbindAttachment({
        attachment_id: nextLogoId,
        resource_type: ATTACHMENT_RESOURCE_TYPES.tenantBrand,
        resource_id: authStore.userInfo.tenantId,
        field: 'logo'
      });
    }
  } finally {
    saving.value = false;
  }
}

function clearSecret(field: Api.Setting.Field) {
  secretInputs[field.key] = '';
  clearedSecretFields.add(field.key);
}

function restoreSecret(field: Api.Setting.Field) {
  clearedSecretFields.delete(field.key);
}

async function handleReset() {
  if (!can(SYSTEM_ACTIONS.settingReset)) return;
  saving.value = true;
  try {
    const { data, error } = await resetSetting(props.definition.key, props.definition.revision);
    if (!error && data) {
      if (isBrandSetting.value) {
        if (originalBrandLogoId.value) {
          await unbindAttachment({
            attachment_id: originalBrandLogoId.value,
            resource_type: ATTACHMENT_RESOURCE_TYPES.tenantBrand,
            resource_id: authStore.userInfo.tenantId,
            field: 'logo'
          });
        }
        await brandStore.apply(data.values);
      }
      window.$message?.success($t('page.setting.resetSuccess'));
      emit('saved');
    }
  } finally {
    saving.value = false;
  }
}

function selectOptions(field: Api.Setting.Field) {
  return (field.options || []).map(option => ({ label: option.label || option.value, value: option.value }));
}

watch(
  () => [props.definition.key, props.definition.revision] as const,
  () => applyDefinition(props.definition),
  { immediate: true }
);
watch(isSemanticSearchSetting, () => loadNavigationIndexStatus(), { immediate: true });
onBeforeUnmount(clearIndexPoll);
</script>

<template>
  <NCard :title="definition.title" size="small" class="card-wrapper">
    <template #header-extra>
      <NSpace v-if="showSave || showReset">
        <NButton v-if="showSave" type="primary" size="small" :loading="saving" @click="handleSave">
          {{ $t('common.confirm') }}
        </NButton>
        <NPopconfirm v-if="showReset" @positive-click="handleReset">
          <template #trigger>
            <NButton size="small" :loading="saving">{{ $t('page.setting.reset') }}</NButton>
          </template>
          {{ $t('page.setting.resetConfirm') }}
        </NPopconfirm>
      </NSpace>
    </template>

    <NAlert v-if="isSemanticSearchSetting" class="mb-16px" :show-icon="false">
      <div class="flex flex-wrap items-center justify-between gap-12px">
        <div class="flex flex-wrap items-center gap-8px">
          <span class="font-500">{{ $t(`${indexTranslationKey}.title`) }}</span>
          <NTag :type="navigationStateType" size="small">
            {{ $t(`${indexTranslationKey}.states.${semanticIndexStatus?.state || 'not_indexed'}`) }}
          </NTag>
          <span v-if="semanticIndexStatus" class="text-12px text-gray-500">
            {{ $t(`${indexTranslationKey}.summary`, semanticIndexStatus) }}
          </span>
        </div>
        <NButton
          size="small"
          :loading="rebuildingIndex || indexStatusLoading"
          :disabled="!can(SYSTEM_ACTIONS.settingUpdate) || isDirty"
          @click="handleRebuildNavigationIndex"
        >
          {{ $t(`${indexTranslationKey}.rebuild`) }}
        </NButton>
      </div>
    </NAlert>
    <NForm ref="formRef" :model="formModel" :rules="formRules" label-placement="left" label-width="140">
      <NFormItem
        v-for="field in definition.fields.filter(item => isFieldVisible(item.key))"
        :key="field.key"
        :label="field.label"
        :path="field.key"
      >
        <div class="w-full">
          <NInput
            v-if="field.type === 'text' && !(isBrandSetting && field.key === 'logo_attachment_id')"
            v-model:value="(formModel[field.key] as string)"
            :maxlength="field.max_length"
          />
          <div
            v-else-if="isBrandSetting && field.key === 'logo_attachment_id'"
            class="flex-col-stretch gap-8px"
          >
            <div class="flex items-center gap-12px">
              <SystemLogo class="size-48px rounded border border-gray-200 p-4px" />
              <span class="text-12px text-gray-500">
                {{ selectedBrandLogo?.original_name || formModel[field.key] || '使用构建内默认 Logo' }}
              </span>
            </div>
            <NSpace v-if="can(SYSTEM_ACTIONS.settingUpdate)">
              <NButton @click="brandPickerShow = true">选择或上传 Logo</NButton>
              <NButton v-if="formModel[field.key]" @click="clearBrandLogo">恢复默认 Logo</NButton>
            </NSpace>
          </div>
          <NInput
            v-else-if="field.type === 'textarea'"
            v-model:value="(formModel[field.key] as string)"
            type="textarea"
            :maxlength="field.max_length"
          />
          <MarkdownEditor
            v-else-if="field.type === 'richtext'"
            v-model="(formModel[field.key] as string)"
            :maxlength="field.max_length"
            :disabled="!can(SYSTEM_ACTIONS.settingUpdate)"
            height="360px"
          />
          <NInputNumber
            v-else-if="field.type === 'number'"
            v-model:value="(formModel[field.key] as number)"
            class="w-full"
            :min="field.min"
            :max="field.max"
            :step="field.step || 1"
          />
          <NSwitch v-else-if="field.type === 'boolean'" v-model:value="(formModel[field.key] as boolean)" />
          <AppSelect
            v-else-if="field.type === 'select'"
            v-model:value="(formModel[field.key] as string)"
            :options="selectOptions(field)"
          />
          <AppSelect
            v-else-if="field.type === 'multi_select'"
            v-model:value="(formModel[field.key] as string[])"
            multiple
            filterable
            :tag="field.allow_custom_values"
            :options="selectOptions(field)"
          />
          <RemoteSelect
            v-else-if="field.type === 'remote_select' && field.remote_source"
            v-model:value="(formModel[field.key] as string)"
            :source="field.remote_source"
          />
          <NColorPicker
            v-else-if="field.type === 'color'"
            v-model:value="(formModel[field.key] as string)"
            :show-alpha="false"
          />
          <div v-else-if="field.type === 'secret'" class="flex-col-stretch gap-8px">
            <NInput
              v-model:value="secretInputs[field.key]"
              type="password"
              show-password-on="click"
              :maxlength="field.max_length"
              autocomplete="new-password"
              :placeholder="
                $t(
                  field.secret_configured ? 'page.setting.secretConfigured' : 'page.setting.secretNotConfigured'
                )
              "
              @update:value="restoreSecret(field)"
            />
            <div class="flex items-center justify-between gap-8px text-12px text-gray-500">
              <span>
                {{
                  $t(
                    field.secret_configured ? 'page.setting.secretKeepHint' : 'page.setting.secretNotConfigured'
                  )
                }}
              </span>
              <NPopconfirm
                v-if="field.secret_configured && !field.required && !clearedSecretFields.has(field.key)"
                @positive-click="clearSecret(field)"
              >
                <template #trigger>
                  <NButton text type="error">{{ $t('page.setting.secretClear') }}</NButton>
                </template>
                {{ $t('page.setting.secretClearConfirm') }}
              </NPopconfirm>
              <NButton v-else-if="clearedSecretFields.has(field.key)" text @click="restoreSecret(field)">
                {{ $t('common.cancel') }}
              </NButton>
            </div>
          </div>
          <div v-if="field.description" class="mt-4px text-12px text-gray-500">{{ field.description }}</div>
        </div>
      </NFormItem>
    </NForm>
    <AttachmentPicker
      v-model:show="brandPickerShow"
      :multiple="false"
      :max-count="1"
      :selected-ids="formModel.logo_attachment_id ? [String(formModel.logo_attachment_id)] : []"
      :allowed-ext="['.png', '.jpg', '.jpeg', '.webp', '.gif']"
      :allowed-mime="['image/png', 'image/jpeg', 'image/webp', 'image/gif']"
      :max-size-bytes="5 * 1024 * 1024"
      @confirm="handleBrandLogoPicked"
    />
  </NCard>
</template>