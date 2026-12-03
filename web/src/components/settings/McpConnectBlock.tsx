import { apiKeysService } from '@/api/apikeys';
import { mcpService } from '@/api/mcp';
import NotificationPopup from '@/components/NotificationPopup';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Copy, KeyRound, TriangleAlert } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';

// Code, not translations: the same in every locale
const API_KEY_PLACEHOLDER = 'YOUR_API_KEY';
const CONNECTOR_HEADER_NAME = 'x-api-key';
const CLAUDE_CODE_MIN_VERSION = '2.1.331';

const codeClassName = 'bg-gray-100 px-1.5 py-0.5 rounded text-gray-800 font-mono text-xs';

type CopyTarget = 'name' | 'url' | 'key' | 'command';

// "Claude MCP YYYY-MM-DD HH:MM UTC" from the current time in UTC, the form of the zip download's key name
function mcpKeyName(now: Date): string {
  const iso = now.toISOString(); // always UTC and zero-padded: YYYY-MM-DDTHH:MM:SS.sssZ
  return `Claude MCP ${iso.slice(0, 10)} ${iso.slice(11, 16)} UTC`;
}

interface CopyBoxProps {
  value: string;
  label: string;
  copied: boolean;
  onCopy: () => void;
  disabled?: boolean;
}

// A read-only value with its own copy button; a long value wraps inside the box
function CopyBox({ value, label, copied, onCopy, disabled = false }: CopyBoxProps) {
  const { t } = useTranslation();

  return (
    // The group carries the accessible name: a code element does not take one
    <div role="group" aria-label={label} className="mt-2">
      <div className="flex items-start gap-2">
        <code className="flex-1 min-w-0 px-3 py-2 text-sm font-mono break-all bg-gray-50 border border-gray-200 rounded-md text-gray-800">
          {value}
        </code>
        <button
          type="button"
          onClick={onCopy}
          disabled={disabled}
          className="flex-shrink-0 p-2 text-gray-500 hover:text-blue-600 disabled:text-gray-300 disabled:cursor-not-allowed transition-colors"
          title={t('settings.apiKeys.created.copy')}
          aria-label={`${t('settings.apiKeys.created.copy')}: ${label}`}
        >
          {copied ? <Check size={18} className="text-green-600" /> : <Copy size={18} />}
        </button>
      </div>
      {/* Always rendered: a status element that appears together with its text is not announced reliably */}
      <p role="status" className={copied ? 'mt-1 text-sm text-green-600' : 'sr-only'}>
        {copied ? t('settings.apiKeys.created.copied') : ''}
      </p>
    </div>
  );
}

export default function McpConnectBlock() {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  // The raw key lives only here: it is gone when the tab is left or the page is reloaded
  const [apiKey, setApiKey] = useState<string | null>(null);
  const [copiedTarget, setCopiedTarget] = useState<CopyTarget | null>(null);
  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const copiedTimer = useRef<number | undefined>(undefined);
  // Guards against a second click that arrives before the disabled state is rendered
  const creating = useRef(false);

  useEffect(() => () => window.clearTimeout(copiedTimer.current), []);

  const setupQuery = useQuery({
    queryKey: ['mcpSetup'],
    queryFn: mcpService.getSetup,
    staleTime: Infinity, // depends on the server configuration only
  });

  const createKeyMutation = useMutation({
    // The existing endpoint of the API Keys tab; expiry_days is left out, which means "no expiry".
    // The key goes straight into the component state and nothing is returned, so the mutation cache of the
    // app-wide QueryClient never holds it
    mutationFn: async (): Promise<void> => {
      const created = await apiKeysService.createKey({ name: mcpKeyName(new Date()) });
      setApiKey(created.key);
    },
    // No cache entry outlives the block
    gcTime: 0,
    onError: () => {
      // Fixed localized message only: the error carries the server's text, which is never shown
      setErrorMessage(t('settings.ai.mcp.key.error'));
    },
    // Also after a failure: the key may already exist if the response broke off mid-transfer
    onSettled: () => {
      creating.current = false;
      queryClient.invalidateQueries({ queryKey: ['apiKeys'] });
    },
  });

  const handleCreateKey = () => {
    if (creating.current) return;
    creating.current = true;
    createKeyMutation.mutate();
  };

  const handleCopy = async (target: CopyTarget, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      setErrorMessage(t('settings.ai.mcp.copyFailed'));
      return;
    }
    setCopiedTarget(target);
    window.clearTimeout(copiedTimer.current);
    copiedTimer.current = window.setTimeout(() => setCopiedTarget(null), 2000);
  };

  const setup = setupQuery.data;
  const keyValue = apiKey ?? API_KEY_PLACEHOLDER;
  const command = setup
    ? `claude mcp add --transport http ${setup.server_name} ${setup.url} --header "X-API-Key: ${keyValue}"`
    : '';

  return (
    <div className="bg-white rounded-lg shadow-md p-6">
      <h3 className="text-xl font-semibold text-gray-800 mb-2">{t('settings.ai.mcp.title')}</h3>
      <p className="text-gray-600 mb-2">{t('settings.ai.mcp.intro')}</p>
      <p className="text-gray-600 mb-6">{t('settings.ai.mcp.skillNote')}</p>

      {setupQuery.isPending ? (
        <p className="text-gray-500">{t('common.loading')}</p>
      ) : !setup ? (
        <div className="space-y-3">
          <p role="alert" className="text-sm text-red-600">{t('settings.ai.mcp.setupError')}</p>
          <button
            type="button"
            onClick={() => setupQuery.refetch()}
            disabled={setupQuery.isFetching}
            className="px-4 py-2 border border-gray-300 rounded-md hover:bg-gray-50 disabled:text-gray-400 disabled:cursor-not-allowed transition-colors"
          >
            {t('settings.ai.mcp.retry')}
          </button>
        </div>
      ) : (
        <div className="space-y-6">
          {/* Key */}
          <div className="space-y-3">
            <button
              type="button"
              onClick={handleCreateKey}
              disabled={createKeyMutation.isPending}
              className="inline-flex items-center gap-2 px-6 py-2 bg-blue-500 text-white rounded-md hover:bg-blue-600 disabled:bg-gray-400 disabled:cursor-not-allowed transition-colors"
            >
              <KeyRound size={18} />
              {createKeyMutation.isPending ? t('settings.ai.mcp.key.creating') : t('settings.ai.mcp.key.create')}
            </button>
            {/* Inline and always rendered (announced when filled): it stays visible while the key is copied */}
            <p role="status" className={apiKey ? 'text-sm text-green-600' : 'sr-only'}>
              {apiKey ? t('settings.ai.mcp.key.created') : ''}
            </p>
            <p className="text-sm text-gray-600">
              <Trans
                i18nKey="settings.ai.mcp.key.placeholderNote"
                values={{ placeholder: API_KEY_PLACEHOLDER }}
                components={{ code: <code className={codeClassName} /> }}
              />
            </p>
            <p className="text-sm text-gray-600">{t('settings.ai.mcp.key.note')}</p>
          </div>

          {/* Primary: claude.ai custom connector */}
          <div>
            <h4 className="text-lg font-semibold text-gray-800 mb-3">{t('settings.ai.mcp.connector.title')}</h4>
            {/* Temporary workaround: global.css resets list-style on every li outside the Tailwind layers, so only an
                important utility on the items shows the numbers. Remove it together with that rule */}
            <ol className="ml-5 space-y-3 text-sm text-gray-700 [&>li]:list-decimal!">
              <li>{t('settings.ai.mcp.connector.step1')}</li>
              <li>
                {t('settings.ai.mcp.connector.step2')}
                <CopyBox
                  value={setup.connector_name}
                  label={t('settings.ai.mcp.fields.name')}
                  copied={copiedTarget === 'name'}
                  onCopy={() => handleCopy('name', setup.connector_name)}
                />
              </li>
              <li>
                {t('settings.ai.mcp.connector.step3')}
                <CopyBox
                  value={setup.url}
                  label={t('settings.ai.mcp.fields.url')}
                  copied={copiedTarget === 'url'}
                  onCopy={() => handleCopy('url', setup.url)}
                />
              </li>
              <li>{t('settings.ai.mcp.connector.step4')}</li>
              <li>
                <Trans
                  i18nKey="settings.ai.mcp.connector.step5"
                  values={{ header: CONNECTOR_HEADER_NAME }}
                  components={{ code: <code className={codeClassName} /> }}
                />
                <CopyBox
                  value={keyValue}
                  label={t('settings.ai.mcp.fields.key')}
                  copied={copiedTarget === 'key'}
                  onCopy={() => handleCopy('key', keyValue)}
                  // The placeholder is not worth copying: a connector saved with it has to be added again
                  disabled={apiKey === null}
                />
              </li>
            </ol>
            <p className="mt-3 text-sm text-gray-600">{t('settings.ai.mcp.connector.note')}</p>
          </div>

          {/* Secondary: Claude Code */}
          <div className="pt-4 border-t border-gray-200">
            <h4 className="text-base font-semibold text-gray-700 mb-2">{t('settings.ai.mcp.claudeCode.title')}</h4>
            <p className="text-sm text-gray-700">{t('settings.ai.mcp.claudeCode.description')}</p>
            <CopyBox
              value={command}
              label={t('settings.ai.mcp.fields.command')}
              copied={copiedTarget === 'command'}
              onCopy={() => handleCopy('command', command)}
            />
            <p className="mt-3 text-sm text-gray-600">
              {t('settings.ai.mcp.claudeCode.skillNote', { version: CLAUDE_CODE_MIN_VERSION })}
            </p>
          </div>

          {/* Secret key warning */}
          <div className="flex items-start gap-2 text-sm text-amber-600">
            <TriangleAlert size={18} className="flex-shrink-0 mt-0.5" />
            <p>{t('settings.ai.mcp.warning')}</p>
          </div>
        </div>
      )}

      {errorMessage && (
        <NotificationPopup type="error" message={errorMessage} onClose={() => setErrorMessage(null)} />
      )}
    </div>
  );
}
