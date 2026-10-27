import i18next from 'i18next';

// This independent portal currently uses Chinese; keep new controls translatable
// without changing the language of the existing screens.
export const testingI18n = i18next.createInstance();
void testingI18n.init({
  lng: 'zh',
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
  resources: {
    en: {
      translation: {
        'Recovering checks': 'Restoring previously submitted checks. Please wait.',
        'Batch started': 'Checks are queued in the background. You can leave this page.',
        'Batch already running':
          'Checks are still running in the background. A second batch will not be submitted.',
        'Batch finished':
          'Background checks finished: {{completed}}/{{total}}, execution errors: {{failed}}.',
        'Background checking': 'Checks in progress',
        'Batch progress':
          'Completed {{completed}}/{{total}} · Running {{active}} · Queued {{queued}}',
        'Queued for checking': 'Queued for checking',
        'Background batch help':
          'About {{count}} credits. Checks continue in the background after refreshing or closing this page.',

        testing_disabled: 'Testing disabled',
        model_excluded: 'Excluded from testing',
        quality_unsupported: 'Quality testing unsupported',
        client_profile_unsupported: 'Quality testing requires an unsupported client profile',
        'Testing enabled': 'Testing enabled',
        'Testing help':
          'Disable to keep this group and its models visible without sending quality or availability checks.',
        'Excluded models': 'Excluded models',
        'Excluded help':
          'These models remain visible, but scheduled, batch and manual checks are skipped. Image models are excluded by default.',
        'Group models help':
          'Both dashboards use this group model list. Quality checks run only for supported models.',
        'Quality groups help':
          'Configure group models and testing switches below. These settings are shared with availability checks.',
        'Target help':
          'Read-only. Change the target in probe.yaml or its environment variable, then restart.',
      },
    },
    zh: {
      translation: {
        'Recovering checks': '后台正在恢复已提交的检测任务，请等待。',
        'Batch started': '已加入后台检测队列，可以离开或刷新页面。',
        'Batch already running': '后台还有检测任务进行中，不会重复提交，请等待完成。',
        'Batch finished': '后台检测已完成 {{completed}}/{{total}}，执行失败 {{failed}} 个。',
        'Background checking': '后台检测进行中',
        'Batch progress': '已完成 {{completed}}/{{total}} · 检测中 {{active}} · 排队中 {{queued}}',
        'Queued for checking': '排队等待检测',
        'Background batch help':
          '约消耗 {{count}} credit。任务在后台排队执行，刷新或关闭页面后继续。',

        testing_disabled: '未启用检测',
        model_excluded: '已排除检测',
        quality_unsupported: '暂不支持质量检测',
        client_profile_unsupported: '质量检测不支持该线路的客户端限制',
        'Testing enabled': '启用检测',
        'Testing help': '关闭后保留分组和模型展示，不发起质量检测或可用性探针。',
        'Excluded models': '不检测的模型',
        'Excluded help': '保留模型展示，跳过定时、一键全测及手动检测。图片模型默认排除。',
        'Group models help': '两个看板共用这份分组模型清单，质量检测仅检测接口支持的模型。',
        'Quality groups help':
          '下方可配置各分组的模型和检测开关。这些设置与可用性检测共用，修改后同时生效。',
        'Target help': '只读。修改 probe.yaml 中对应的目标站或其环境变量后重启。',
      },
    },
    fr: {
      translation: {
        'Recovering checks': 'Restauration des tests déjà envoyés. Veuillez patienter.',
        'Batch started': 'Tests ajoutés à la file en arrière-plan. Vous pouvez quitter cette page.',
        'Batch already running': 'Des tests sont en cours. Aucun nouveau lot ne sera envoyé.',
        'Batch finished': 'Tests terminés : {{completed}}/{{total}}, erreurs : {{failed}}.',
        'Background checking': 'Tests en cours',
        'Batch progress':
          'Terminés {{completed}}/{{total}} · En cours {{active}} · En attente {{queued}}',
        'Queued for checking': 'En attente de test',
        'Background batch help':
          'Environ {{count}} crédits. Les tests continuent après actualisation ou fermeture de la page.',

        testing_disabled: 'Tests désactivés',
        model_excluded: 'Exclu des tests',
        quality_unsupported: 'Test de qualité non pris en charge',
        client_profile_unsupported: 'Profil client de cette route non pris en charge',
        'Testing enabled': 'Activer les tests',
        'Testing help':
          'Désactivez pour conserver ce groupe et ses modèles sans lancer de tests de qualité ni de disponibilité.',
        'Excluded models': 'Modèles exclus',
        'Excluded help':
          'Ces modèles restent visibles, mais tous les tests sont ignorés. Les modèles d’image sont exclus par défaut.',
        'Group models help':
          'Les deux tableaux utilisent cette liste. Seuls les modèles pris en charge sont testés pour la qualité.',
        'Quality groups help':
          'Configurez les modèles et les tests des groupes ci-dessous. Ces réglages sont partagés avec les tests de disponibilité.',
        'Target help':
          'Lecture seule. Modifiez la cible dans probe.yaml ou sa variable d’environnement, puis redémarrez.',
      },
    },
    ja: {
      translation: {
        'Recovering checks': '送信済みの検査を復元しています。お待ちください。',
        'Batch started': 'バックグラウンドの検査キューに追加しました。ページを離れても続行します。',
        'Batch already running': '検査が進行中のため、重複送信しません。完了をお待ちください。',
        'Batch finished': '検査完了 {{completed}}/{{total}}、実行エラー {{failed}} 件。',
        'Background checking': 'バックグラウンド検査中',
        'Batch progress': '完了 {{completed}}/{{total}} · 実行中 {{active}} · 待機中 {{queued}}',
        'Queued for checking': '検査待機中',
        'Background batch help':
          '約 {{count}} クレジット。ページの再読み込みや終了後も検査は続行します。',

        testing_disabled: '検査無効',
        model_excluded: '検査対象外',
        quality_unsupported: '品質検査非対応',
        client_profile_unsupported: 'この経路のクライアント制限には品質検査が非対応です',
        'Testing enabled': '検査を有効化',
        'Testing help':
          '無効にしてもグループとモデルは表示され、品質検査と可用性検査は実行されません。',
        'Excluded models': '検査対象外のモデル',
        'Excluded help':
          '表示を維持し、自動・一括・手動検査をスキップします。画像モデルは初期設定で対象外です。',
        'Group models help': '両画面でこの一覧を共有します。品質検査は対応モデルのみ実行します。',
        'Quality groups help':
          '下でグループのモデルと検査設定を変更できます。可用性検査と設定を共有します。',
        'Target help':
          '読み取り専用です。probe.yaml または環境変数の対象アドレスを変更して再起動してください。',
      },
    },
    ru: {
      translation: {
        'Recovering checks': 'Восстановление отправленных проверок. Подождите.',
        'Batch started': 'Проверки добавлены в фоновую очередь. Страницу можно закрыть.',
        'Batch already running': 'Проверки ещё выполняются. Повторная отправка не производится.',
        'Batch finished': 'Завершено {{completed}}/{{total}}, ошибок выполнения: {{failed}}.',
        'Background checking': 'Идут фоновые проверки',
        'Batch progress':
          'Завершено {{completed}}/{{total}} · Выполняется {{active}} · В очереди {{queued}}',
        'Queued for checking': 'В очереди на проверку',
        'Background batch help':
          'Около {{count}} кредитов. Проверки продолжатся после обновления или закрытия страницы.',

        testing_disabled: 'Проверки отключены',
        model_excluded: 'Исключено из проверок',
        quality_unsupported: 'Проверка качества не поддерживается',
        client_profile_unsupported:
          'Проверка качества не поддерживает ограничения клиента этого маршрута',
        'Testing enabled': 'Включить проверки',
        'Testing help':
          'При отключении группа и модели остаются видимыми, но проверки качества и доступности не выполняются.',
        'Excluded models': 'Исключённые модели',
        'Excluded help':
          'Модели остаются видимыми, все проверки пропускаются. Модели изображений исключены по умолчанию.',
        'Group models help':
          'Оба экрана используют этот список. Качество проверяется только для поддерживаемых моделей.',
        'Quality groups help':
          'Настройте модели и проверки групп ниже. Эти настройки общие с проверками доступности.',
        'Target help':
          'Только чтение. Измените адрес в probe.yaml или переменной окружения и перезапустите сервис.',
      },
    },
    vi: {
      translation: {
        'Recovering checks': 'Đang khôi phục các kiểm tra đã gửi. Vui lòng đợi.',
        'Batch started': 'Đã thêm vào hàng đợi kiểm tra nền. Bạn có thể rời trang.',
        'Batch already running': 'Kiểm tra nền vẫn đang chạy. Sẽ không gửi thêm đợt trùng lặp.',
        'Batch finished': 'Đã hoàn tất {{completed}}/{{total}}, lỗi thực thi: {{failed}}.',
        'Background checking': 'Đang kiểm tra nền',
        'Batch progress':
          'Hoàn tất {{completed}}/{{total}} · Đang chạy {{active}} · Đang đợi {{queued}}',
        'Queued for checking': 'Đang đợi kiểm tra',
        'Background batch help':
          'Khoảng {{count}} credit. Kiểm tra vẫn tiếp tục sau khi tải lại hoặc đóng trang.',

        testing_disabled: 'Đã tắt kiểm tra',
        model_excluded: 'Đã loại khỏi kiểm tra',
        quality_unsupported: 'Chưa hỗ trợ kiểm tra chất lượng',
        client_profile_unsupported:
          'Kiểm tra chất lượng không hỗ trợ giới hạn ứng dụng của tuyến này',
        'Testing enabled': 'Bật kiểm tra',
        'Testing help':
          'Tắt để vẫn hiển thị nhóm và mô hình nhưng không thực hiện kiểm tra chất lượng hoặc khả dụng.',
        'Excluded models': 'Mô hình không kiểm tra',
        'Excluded help':
          'Vẫn hiển thị nhưng bỏ qua kiểm tra định kỳ, hàng loạt và thủ công. Mô hình ảnh được loại theo mặc định.',
        'Group models help':
          'Hai màn hình dùng chung danh sách này. Chỉ kiểm tra chất lượng với mô hình được hỗ trợ.',
        'Quality groups help':
          'Cấu hình mô hình và tùy chọn kiểm tra nhóm bên dưới. Các cài đặt này dùng chung với kiểm tra khả dụng.',
        'Target help':
          'Chỉ đọc. Đổi địa chỉ trong probe.yaml hoặc biến môi trường tương ứng, rồi khởi động lại.',
      },
    },
  },
});
