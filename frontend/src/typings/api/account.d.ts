declare namespace Api {
  namespace Account {
    type ActivationStatus = 'enabled' | 'disabled';

    interface RoleBrief {
      id: string;
      code: string;
      name: string;
      status: ActivationStatus;
      is_builtin: boolean;
    }

    interface Record {
      id: string;
      username: string;
      display_name: string;
      status: ActivationStatus;
      org_id?: string;
      dept_id?: string;
      roles: RoleBrief[];
      is_admin: boolean;
      created_at: string;
      updated_at: string;
    }

    interface ListParams {
      page: number;
      page_size: number;
      sort_by?: string;
      sort_dir?: 'asc' | 'desc';
      keyword?: string;
      status?: ActivationStatus | '';
      role_id?: string;
    }

    interface ListResult {
      page: number;
      page_size: number;
      total: number;
      items: Record[];
    }

    interface CreateParams {
      username: string;
      display_name: string;
      password: string;
      status: ActivationStatus;
      role_ids: string[];
      org_id?: string;
      dept_id?: string;
    }

    interface UpdateParams {
      id: string;
      display_name: string;
      org_id?: string;
      dept_id?: string;
    }

    interface ManagedIdentity {
      id: string;
      provider: string;
      masked_subject: string;
      masked_normalized_identifier: string;
      verified_at: string;
    }

    interface BindIdentityParams {
      account_id: string;
      provider: string;
      subject: string;
      normalized_identifier: string;
    }
  }
}
