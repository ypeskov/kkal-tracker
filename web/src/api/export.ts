import { apiFetch } from './client';

export type ExportDataType = 'weight' | 'food' | 'both';
export type DeliveryType = 'download' | 'email';

export interface ExportRequest {
  date_from: string;
  date_to: string;
  data_type: ExportDataType;
  delivery_type: DeliveryType;
}

export interface ExportEmailResponse {
  message: string;
}

class ExportService {
  private getHeaders() {
    return {
      'Content-Type': 'application/json',
    };
  }

  async exportData(request: ExportRequest): Promise<Blob | ExportEmailResponse> {
    const response = await apiFetch('/api/export', {
      method: 'POST',
      headers: this.getHeaders(),
      body: JSON.stringify(request),
    });

    if (!response.ok) {
      const error = await response.json().catch(() => ({ message: 'Export failed' }));
      throw new Error(error.message || 'Export failed');
    }

    // Check if response is file (download) or JSON (email)
    const contentType = response.headers.get('Content-Type');
    if (contentType?.includes('application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')) {
      return response.blob();
    }
    return response.json();
  }
}

export const exportService = new ExportService();
