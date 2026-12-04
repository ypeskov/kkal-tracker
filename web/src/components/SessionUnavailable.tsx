import { useTranslation } from 'react-i18next';
import { CloudOff, Loader2 } from 'lucide-react';

interface SessionUnavailableProps {
  onRetry: () => void;
  // A retry is running: the button is disabled and shows progress, so it cannot send the requests again
  retrying?: boolean;
}

// Shown when the session could not be checked (network error, rate limit, server error): the session may well be
// alive, so this is not the login screen
export default function SessionUnavailable({ onRetry, retrying = false }: SessionUnavailableProps) {
  const { t } = useTranslation();

  return (
    <div className="min-h-screen bg-gray-100 flex items-center justify-center px-4">
      {/* w-80 like the login card: max-w-sm resolves to the theme's --spacing-sm here. The title is a heading by
          role: the unlayered h1–h6 rules of global.css would override its size */}
      <div role="alert" className="bg-white rounded-lg shadow-md p-6 w-80 max-w-full text-center">
        <CloudOff size={32} className="mx-auto mb-3 text-gray-400" aria-hidden="true" />
        <p role="heading" aria-level={1} className="text-lg font-semibold text-gray-800 mb-2">
          {t('auth.sessionUnavailableTitle')}
        </p>
        <p className="text-sm text-gray-600 mb-6">{t('auth.sessionUnavailable')}</p>
        <button
          type="button"
          onClick={onRetry}
          disabled={retrying}
          aria-busy={retrying}
          className="inline-flex items-center gap-2 px-6 py-2 bg-blue-500 text-white rounded-md hover:bg-blue-600 disabled:bg-gray-400 disabled:cursor-not-allowed transition-colors"
        >
          {retrying && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}
          {retrying ? t('auth.retrying') : t('auth.retry')}
        </button>
      </div>
    </div>
  );
}
