import { useTranslation } from 'react-i18next';
import { portalI18n } from '../../lib/i18n';

export default function ModelQualityPage() {
  const { t } = useTranslation(undefined, { i18n: portalI18n });

  return (
    <div style={{ height: 'calc(100vh - 56px)', minHeight: '70vh' }}>
      <iframe
        src="https://cctest.lingmiaoai.com/embed"
        title={t('Model quality')}
        style={{ display: 'block', border: 0, width: '100%', height: '100%' }}
        sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
        referrerPolicy="no-referrer"
      />
    </div>
  );
}
