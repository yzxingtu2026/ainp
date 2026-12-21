import type { AxiosError, AxiosResponse } from 'axios';
import { BACKEND_ERROR_CODE, createFlatRequest, createRequest } from '@sa/axios';
import { useAuthStore } from '@/store/modules/auth';
import { localStg } from '@/utils/storage';
import { getServiceBaseURL } from '@/utils/service';
import { $t } from '@/locales';
import { getAuthorization, handleExpiredRequest, showErrorMsg } from './shared';
import { backendMessage, getRequestErrorMessage, shouldShowGlobalRequestError } from './error';
import type { AinPEnvelope, RequestInstanceState } from './type';

const isHttpProxy = import.meta.env.DEV && import.meta.env.VITE_HTTP_PROXY === 'Y';
const { baseURL, otherBaseURL } = getServiceBaseURL(import.meta.env, isHttpProxy);

/** 读取当前前端语言，返回后端可识别的 Accept-Language 值 */
function getAcceptLanguage(): string {
  const lang = localStg.get('lang') || 'zh-CN';
  return lang;
}

export const request = createFlatRequest(
  {
    baseURL,
    headers: {}
  },
  {
    defaultState: {
      errMsgStack: [],
      refreshTokenPromise: null
    } as RequestInstanceState,
    transform(response: AxiosResponse<AinPEnvelope<any>>) {
      return response.data.data;
    },
    async onRequest(config) {
      const Authorization = getAuthorization();
      Object.assign(config.headers, { Authorization, 'Accept-Language': getAcceptLanguage() });

      // Inject Idempotency-Key if set in config metadata
      const requestConfig = config as typeof config & { idempotencyKey?: string };
      const { idempotencyKey } = requestConfig;
      if (idempotencyKey) {
        Object.assign(config.headers, { 'Idempotency-Key': idempotencyKey });
      }

      return config;
    },
    isBackendSuccess(response) {
      return String(response.data.code) === String(import.meta.env.VITE_SERVICE_SUCCESS_CODE);
    },
    async onBackendFail(response, instance) {
      const authStore = useAuthStore();
      const responseCode = String(response.data.code);
      const msg = backendMessage(response.data);

      function handleLogout() {
        authStore.resetStore();
      }

      function logoutAndCleanup() {
        handleLogout();
        window.removeEventListener('beforeunload', handleLogout);
        request.state.errMsgStack = request.state.errMsgStack.filter(item => item !== msg);
      }

      const expiredTokenCodes = import.meta.env.VITE_SERVICE_EXPIRED_TOKEN_CODES?.split(',').filter(Boolean) || [];
      if (expiredTokenCodes.includes(responseCode)) {
        const retryConfig = response.config as typeof response.config & { authRetried?: boolean };
        if (retryConfig.authRetried) return null;
        const success = await handleExpiredRequest(request.state);
        if (success) {
          const Authorization = getAuthorization();
          retryConfig.authRetried = true;
          Object.assign(response.config.headers, { Authorization, 'Accept-Language': getAcceptLanguage() });
          return instance.request(response.config) as Promise<AxiosResponse>;
        }
        return null;
      }

      const logoutCodes = import.meta.env.VITE_SERVICE_LOGOUT_CODES?.split(',').filter(Boolean) || [];
      if (logoutCodes.includes(responseCode)) {
        handleLogout();
        return null;
      }

      const modalLogoutCodes = import.meta.env.VITE_SERVICE_MODAL_LOGOUT_CODES?.split(',').filter(Boolean) || [];
      if (modalLogoutCodes.includes(responseCode) && msg && !request.state.errMsgStack?.includes(msg)) {
        request.state.errMsgStack = [...(request.state.errMsgStack || []), msg];
        window.addEventListener('beforeunload', handleLogout);
        window.$dialog?.error({
          title: $t('common.error'),
          content: msg,
          positiveText: $t('common.confirm'),
          maskClosable: false,
          closeOnEsc: false,
          onPositiveClick() {
            logoutAndCleanup();
          },
          onClose() {
            logoutAndCleanup();
          }
        });
        return null;
      }

      return null;
    },
    onError(error) {
      const authStore = useAuthStore();
      const axiosError = error as AxiosError<AinPEnvelope>;
      const payload = axiosError.response?.data;
      const showGlobalError = shouldShowGlobalRequestError(axiosError);

      if (axiosError.response?.status === 401) {
        // 权限变更会递增 auth_version，旧 Token 在此失效；必须等登出完成再提示
        void authStore.resetStore().then(() => {
          if (showGlobalError) showErrorMsg(request.state, backendMessage(payload) || $t('request.logoutMsg'));
        });
        return;
      }

      if (axiosError.response?.status === 403) {
        if (showGlobalError) showErrorMsg(request.state, backendMessage(payload) || $t('request.failed'));
        return;
      }

      // HTTP 409/其它业务失败走 Axios error 通道时，只展示信封 message，不泄露 Axios 技术文案。
      const message = getRequestErrorMessage(axiosError, $t('request.failed'));
      let backendErrorCode = '';

      if (error.code === BACKEND_ERROR_CODE) {
        backendErrorCode = String(payload?.code || '');
      } else if (payload && payload.code !== undefined && payload.code !== null) {
        backendErrorCode = String(payload.code);
      }

      // Handle idempotency / concurrency specific errors with user-friendly messages
      const concurrencyCodes = ['40001', '40002', '40003', '40004', '40005'];
      if (concurrencyCodes.includes(backendErrorCode) && payload?.message) {
        if (showGlobalError) showErrorMsg(request.state, payload.message);
        return;
      }

      const modalLogoutCodes = import.meta.env.VITE_SERVICE_MODAL_LOGOUT_CODES?.split(',').filter(Boolean) || [];
      if (modalLogoutCodes.includes(backendErrorCode)) {
        return;
      }

      const expiredTokenCodes = import.meta.env.VITE_SERVICE_EXPIRED_TOKEN_CODES?.split(',').filter(Boolean) || [];
      if (expiredTokenCodes.includes(backendErrorCode)) {
        return;
      }

      if (showGlobalError) showErrorMsg(request.state, message);
    }
  }
);

export const demoRequest = createRequest(
  {
    baseURL: otherBaseURL.demo
  },
  {
    transform(response: AxiosResponse<App.Service.DemoResponse>) {
      return response.data.result;
    },
    async onRequest(config) {
      const { headers } = config;
      const token = localStg.get('token');
      const Authorization = token ? `Bearer ${token}` : null;
      Object.assign(headers, { Authorization, 'Accept-Language': getAcceptLanguage() });
      return config;
    },
    isBackendSuccess(response) {
      return response.data.status === '200';
    },
    async onBackendFail(_response) {},
    onError(error) {
      if (!shouldShowGlobalRequestError(error)) return;
      window.$message?.error(getRequestErrorMessage(error, $t('request.failed')));
    }
  }
);

export { getRequestErrorMessage, getStandaloneErrorMessage, isRequestError, isRevisionConflictError } from './error';
export type { RequestErrorOptions } from './type';
