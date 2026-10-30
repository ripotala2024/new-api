import i18next from 'i18next';

// Keep the portal's existing Chinese UI while making new labels translatable.
export const portalI18n = i18next.createInstance();
void portalI18n.init({
  lng: 'zh',
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
  resources: {
    en: { translation: { 'Model quality': 'Model quality' } },
    zh: { translation: { 'Model quality': '模型质量' } },
    fr: { translation: { 'Model quality': 'Qualité des modèles' } },
    ja: { translation: { 'Model quality': 'モデル品質' } },
    ru: { translation: { 'Model quality': 'Качество моделей' } },
    vi: { translation: { 'Model quality': 'Chất lượng mô hình' } },
  },
});
