import i18next from 'i18next';

// Keep the portal's existing Chinese UI while making new labels translatable.
export const portalI18n = i18next.createInstance();
void portalI18n.init({
  lng: 'zh',
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
  resources: {
    en: { translation: { 'Model quality': 'Model quality', 'Model quality (testing)': 'Model quality (testing)' } },
    zh: { translation: { 'Model quality': '模型质量', 'Model quality (testing)': '模型质量（测试中）' } },
    fr: { translation: { 'Model quality': 'Qualité des modèles', 'Model quality (testing)': 'Qualité des modèles (en test)' } },
    ja: { translation: { 'Model quality': 'モデル品質', 'Model quality (testing)': 'モデル品質（テスト中）' } },
    ru: { translation: { 'Model quality': 'Качество моделей', 'Model quality (testing)': 'Качество моделей (тестирование)' } },
    vi: { translation: { 'Model quality': 'Chất lượng mô hình', 'Model quality (testing)': 'Chất lượng mô hình (thử nghiệm)' } },
  },
});
