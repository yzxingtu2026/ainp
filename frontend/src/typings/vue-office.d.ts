declare module '@vue-office/docx/lib/v3/vue-office-docx.mjs' {
  import type { DefineComponent } from 'vue';

  const VueOfficeDocx: DefineComponent<{
    src: string | ArrayBuffer | Blob;
    options?: Record<string, unknown>;
  }>;
  export default VueOfficeDocx;
}

declare module '@vue-office/excel/lib/v3/vue-office-excel.mjs' {
  import type { DefineComponent } from 'vue';

  const VueOfficeExcel: DefineComponent<{
    src: string | ArrayBuffer | Blob;
    options?: Record<string, unknown>;
  }>;
  export default VueOfficeExcel;
}

declare module '@vue-office/pdf/lib/v3/vue-office-pdf.mjs' {
  import type { DefineComponent } from 'vue';

  const VueOfficePdf: DefineComponent<{
    src: string | ArrayBuffer | Blob;
    options?: Record<string, unknown>;
  }>;
  export default VueOfficePdf;
}
