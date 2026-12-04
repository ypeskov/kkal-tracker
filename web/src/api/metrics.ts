import { apiFetch } from './client';

const API_BASE_URL = '/api';

export interface HealthMetrics {
  bmi?: number;
  bmi_category?: string;
  bmr?: number;
  tdee?: number;
  activity_level?: string;
  health_status?: string;
}

const getHeaders = () => ({
  'Content-Type': 'application/json',
});

export const metricsService = {
  getHealthMetrics: async (): Promise<HealthMetrics> => {
    const response = await apiFetch(`${API_BASE_URL}/metrics`, {
      method: 'GET',
      headers: getHeaders(),
    });

    if (!response.ok) {
      throw new Error('Failed to fetch health metrics');
    }

    return response.json();
  },
};
