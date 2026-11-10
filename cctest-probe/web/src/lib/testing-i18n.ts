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
        'Public visibility': 'Public visibility',
        'Group public visibility': 'Group public visibility',
        'Public visibility help': 'Hide this group from visitors while retaining administrator access and testing. Applies to both dashboards.',
        'Model controls': 'Model controls',
        'Model controls help': 'Visibility and testing are independent. Hidden models can still be tested and viewed by administrators. Group switches take precedence; unsupported models remain excluded from quality checks.',
        'We pay cctest to assess model quality': 'We pay cctest to assess model quality',
        'Visit cctest to test model quality': 'Test on the cctest website',
        'Recent deep checks': 'Last {{count}} deep checks',
        'Latest seven checks': 'Latest 7 quality checks',
        'Latest check time': 'Latest check: {{time}}',
        'Never checked': 'Never checked',
        'Trend load failed': 'Unable to load the trend.',
        'Retry trend': 'Retry',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': 'Check failed',
        'Trend interaction help': 'Click a point to view that check. Failed checks appear below the score axis.',
        'No checks in seven days': 'No checks in the last 7 days.',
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
        'Bedrock quality unsupported': 'This resource is provided by AWS Bedrock and does not currently support model intelligence testing.',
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
        'Manual test': 'Manual test',
        'Manual test group scored': 'With manual test results',
        'Manual test of model': '{{model}} · manual test',
        'Manual test screenshot': '{{model}} manual test screenshot',
        'Manual test date': 'Tested on {{date}}',
        'Manual test not public': 'Not public',
        'Manual test not public help':
          'Configured but hidden from visitors. Only administrators can see it.',
        'Manual test no conclusion': 'No written conclusion',
        'No manual test results configured yet':
          'No manual test results yet. Most models do not need one — add it only where a human actually ran the test.',
        'Manual test applies immediately':
          'Changes on this tab take effect immediately. No need to save.',
        'Manual test image missing': 'Image file missing',
        'Manual test orphan': 'No longer in configuration',
      },
    },
    zh: {
      translation: {
        'Public visibility': '公开显示',
        'Group public visibility': '分组公开显示',
        'Public visibility help': '关闭后，访客看不到该分组，管理员仍可查看，检测照常运行。对质量与可用性看板同时生效。',
        'Model controls': '模型开关',
        'Model controls help': '公开显示与参与检测独立控制，可只检测、不公开；管理员始终能查看模型和历史结果。分组开关优先，不支持质量检测的模型仍会跳过。',
        'We pay cctest to assess model quality': '本站付费委托 cctest 进行模型质量检测',
        'Visit cctest to test model quality': '前往 cctest 官网测试',
        'Recent deep checks': '近 {{count}} 次深测',
        'Latest seven checks': '最近 7 次质量检测',
        'Latest check time': '最近一次检测：{{time}}',
        'Never checked': '从未检测',
        'Trend load failed': '趋势加载失败',
        'Retry trend': '重试',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': '检测失败',
        'Trend interaction help': '点击数据点查看该次详情；失败记录显示在分数轴下方。',
        'No checks in seven days': '最近 7 天暂无检测记录',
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
        'Bedrock quality unsupported': '资源来自AWS的Bedrock，该资源暂不支持模型智力检测',
        client_profile_unsupported: '质量检测不支持该线路的客户端限制',
        'Testing enabled': '启用检测',
        'Testing help': '关闭后保留分组和模型展示，不发起质量检测或可用性探针。',
        'Excluded models': '不检测的模型',
        'Excluded help': '保留模型展示，跳过定时、一键全测及手动检测。图片模型默认排除。',
        'Group models help': '两个看板共用这份分组模型清单，质量检测仅检测接口支持的模型。',
        'Quality groups help':
          '下方可配置各分组的模型和检测开关。这些设置与可用性检测共用，修改后同时生效。',
        'Target help': '只读。修改 probe.yaml 中对应的目标站或其环境变量后重启。',
        'Manual test': '人工实测',
        'Manual test group scored': '含人工实测',
        'Manual test of model': '{{model}} · 人工实测',
        'Manual test screenshot': '{{model}} 人工实测结果截图',
        'Manual test date': '实测日期 {{date}}',
        'Manual test not public': '未对外',
        'Manual test not public help': '已配置但访客看不到，只有管理员可见。',
        'Manual test no conclusion': '未填写结论',
        'No manual test results configured yet':
          '还没有配置人工实测结果。多数模型不需要——只在确实人工测过的那几个上添加即可。',
        'Manual test applies immediately': '此页改动立即生效，不需要保存。',
        'Manual test image missing': '图片文件缺失',
        'Manual test orphan': '该组合已不在配置中',
      },
    },
    fr: {
      translation: {
        'Public visibility': 'Affichage public',
        'Group public visibility': 'Affichage public du groupe',
        'Public visibility help': 'Masque le groupe aux visiteurs sans bloquer les tests ni l’accès administrateur. S’applique aux deux tableaux de bord.',
        'Model controls': 'Contrôles des modèles',
        'Model controls help': 'Affichage et tests sont indépendants. Les administrateurs peuvent tester et consulter les modèles masqués. Les réglages du groupe sont prioritaires ; les modèles incompatibles restent exclus des tests de qualité.',
        'We pay cctest to assess model quality': 'Notre site rémunère cctest pour évaluer la qualité des modèles',
        'Visit cctest to test model quality': 'Tester sur le site de cctest',
        'Recent deep checks': '{{count}} derniers tests approfondis',
        'Latest seven checks': 'Les 7 derniers tests de qualité',
        'Latest check time': 'Dernier test : {{time}}',
        'Never checked': 'Jamais testé',
        'Trend load failed': 'Impossible de charger la courbe.',
        'Retry trend': 'Réessayer',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': 'Échec du test',
        'Trend interaction help': 'Cliquez sur un point pour voir ses détails. Les échecs apparaissent sous l’axe des scores.',
        'No checks in seven days': 'Aucun test au cours des 7 derniers jours.',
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
        'Bedrock quality unsupported': 'Cette ressource provient d’AWS Bedrock et ne prend pas encore en charge les tests d’intelligence des modèles.',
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
        'Manual test': 'Test manuel',
        'Manual test group scored': 'Avec test manuel',
        'Manual test of model': '{{model}} · test manuel',
        'Manual test screenshot': 'Capture du test manuel de {{model}}',
        'Manual test date': 'Testé le {{date}}',
        'Manual test not public': 'Non public',
        'Manual test not public help':
          'Configuré mais masqué aux visiteurs. Seuls les administrateurs le voient.',
        'Manual test no conclusion': 'Aucune conclusion rédigée',
        'No manual test results configured yet':
          'Aucun test manuel pour le moment. La plupart des modèles n’en ont pas besoin : ajoutez-en uniquement là où un test humain a réellement eu lieu.',
        'Manual test applies immediately':
          'Les modifications de cet onglet prennent effet immédiatement. Aucun enregistrement requis.',
        'Manual test image missing': 'Fichier image manquant',
        'Manual test orphan': 'Absent de la configuration',
      },
    },
    ja: {
      translation: {
        'Public visibility': '一般公開',
        'Group public visibility': 'グループの一般公開',
        'Public visibility help': 'オフにすると訪問者には非表示になります。管理者の閲覧と検査は継続します。両方のダッシュボードに適用されます。',
        'Model controls': 'モデルの設定',
        'Model controls help': '公開と検査は個別に設定できます。非公開モデルも管理者は検査と履歴の閲覧が可能です。グループ設定が優先され、品質検査に非対応のモデルは引き続きスキップされます。',
        'We pay cctest to assess model quality': '当サイトは cctest に有料でモデル品質検査を委託しています',
        'Visit cctest to test model quality': 'cctest 公式サイトでテスト',
        'Recent deep checks': '直近 {{count}} 回の詳細検査',
        'Latest seven checks': '直近7回の品質検査',
        'Latest check time': '最終検査：{{time}}',
        'Never checked': '未検査',
        'Trend load failed': '推移を読み込めませんでした。',
        'Retry trend': '再試行',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': '検査失敗',
        'Trend interaction help': '点をクリックすると詳細が表示されます。失敗した検査はスコア軸の下に表示されます。',
        'No checks in seven days': '過去7日間の検査記録はありません。',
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
        'Bedrock quality unsupported': 'このリソースは AWS Bedrock から提供されており、現在モデルの知能評価には対応していません。',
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
        'Manual test': '手動テスト',
        'Manual test group scored': '人手評価あり',
        'Manual test of model': '{{model}} · 手動テスト',
        'Manual test screenshot': '{{model}} の手動テスト結果のスクリーンショット',
        'Manual test date': 'テスト日 {{date}}',
        'Manual test not public': '非公開',
        'Manual test not public help': '設定済みですが訪問者には表示されません。管理者のみ閲覧できます。',
        'Manual test no conclusion': '結論は未記入',
        'No manual test results configured yet':
          '手動テストの結果はまだありません。ほとんどのモデルには不要です。実際に人が試したモデルにだけ追加してください。',
        'Manual test applies immediately': 'このタブの変更は即時反映されます。保存は不要です。',
        'Manual test image missing': '画像ファイルがありません',
        'Manual test orphan': '現在の設定に存在しません',
      },
    },
    ru: {
      translation: {
        'Public visibility': 'Публичный показ',
        'Group public visibility': 'Публичный показ группы',
        'Public visibility help': 'Скрывает группу от посетителей, сохраняя проверки и доступ администратора. Действует на обеих панелях.',
        'Model controls': 'Настройки моделей',
        'Model controls help': 'Показ и проверки независимы. Администратор может проверять скрытые модели и просматривать историю. Настройки группы имеют приоритет; неподдерживаемые модели по-прежнему исключены из проверок качества.',
        'We pay cctest to assess model quality': 'Наш сайт оплачивает проверку качества моделей сервисом cctest',
        'Visit cctest to test model quality': 'Протестировать на сайте cctest',
        'Recent deep checks': 'Последние глубокие проверки: {{count}}',
        'Latest seven checks': 'Последние 7 проверок качества',
        'Latest check time': 'Последняя проверка: {{time}}',
        'Never checked': 'Проверок ещё не было',
        'Trend load failed': 'Не удалось загрузить график.',
        'Retry trend': 'Повторить',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': 'Ошибка проверки',
        'Trend interaction help': 'Нажмите на точку для просмотра деталей. Ошибки показаны под осью оценок.',
        'No checks in seven days': 'За последние 7 дней проверок не было.',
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
        'Bedrock quality unsupported': 'Этот ресурс предоставляется AWS Bedrock и пока не поддерживает оценку интеллекта модели.',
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
        'Manual test': 'Ручная проверка',
        'Manual test group scored': 'С результатами ручной проверки',
        'Manual test of model': '{{model}} · ручная проверка',
        'Manual test screenshot': 'Снимок ручной проверки {{model}}',
        'Manual test date': 'Дата проверки {{date}}',
        'Manual test not public': 'Не публично',
        'Manual test not public help':
          'Настроено, но скрыто от посетителей. Видно только администраторам.',
        'Manual test no conclusion': 'Заключение не заполнено',
        'No manual test results configured yet':
          'Ручных проверок пока нет. Большинству моделей они не нужны — добавляйте только там, где проверку действительно проводил человек.',
        'Manual test applies immediately':
          'Изменения на этой вкладке применяются сразу. Сохранять не нужно.',
        'Manual test image missing': 'Файл изображения отсутствует',
        'Manual test orphan': 'Отсутствует в конфигурации',
      },
    },
    vi: {
      translation: {
        'Public visibility': 'Hiển thị công khai',
        'Group public visibility': 'Hiển thị công khai nhóm',
        'Public visibility help': 'Ẩn nhóm với khách nhưng vẫn kiểm tra và cho quản trị viên xem. Áp dụng cho cả hai bảng theo dõi.',
        'Model controls': 'Tùy chọn mô hình',
        'Model controls help': 'Hiển thị và kiểm tra độc lập. Quản trị viên vẫn có thể kiểm tra và xem lịch sử mô hình ẩn. Cài đặt nhóm được ưu tiên; mô hình không tương thích vẫn được bỏ qua khi kiểm tra chất lượng.',
        'We pay cctest to assess model quality': 'Trang web của chúng tôi trả phí cho cctest để kiểm tra chất lượng mô hình',
        'Visit cctest to test model quality': 'Kiểm tra trên trang web cctest',
        'Recent deep checks': '{{count}} lần kiểm tra chuyên sâu gần nhất',
        'Latest seven checks': '7 lần kiểm tra chất lượng gần nhất',
        'Latest check time': 'Lần kiểm tra gần nhất: {{time}}',
        'Never checked': 'Chưa kiểm tra',
        'Trend load failed': 'Không tải được biểu đồ.',
        'Retry trend': 'Thử lại',
        'Trend point': '{{time}} · {{score}}',
        'Check failed': 'Kiểm tra thất bại',
        'Trend interaction help': 'Nhấp vào một điểm để xem chi tiết. Các lần kiểm tra thất bại nằm dưới trục điểm.',
        'No checks in seven days': 'Không có lần kiểm tra nào trong 7 ngày qua.',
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
        'Bedrock quality unsupported': 'Tài nguyên này được cung cấp bởi AWS Bedrock và hiện chưa hỗ trợ đánh giá trí tuệ mô hình.',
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
        'Manual test': 'Kiểm tra thủ công',
        'Manual test group scored': 'Có kết quả kiểm tra tay',
        'Manual test of model': '{{model}} · kiểm tra thủ công',
        'Manual test screenshot': 'Ảnh chụp kết quả kiểm tra thủ công của {{model}}',
        'Manual test date': 'Ngày kiểm tra {{date}}',
        'Manual test not public': 'Chưa công khai',
        'Manual test not public help':
          'Đã cấu hình nhưng khách không thấy. Chỉ quản trị viên xem được.',
        'Manual test no conclusion': 'Chưa ghi kết luận',
        'No manual test results configured yet':
          'Chưa có kết quả kiểm tra thủ công. Phần lớn mô hình không cần — chỉ thêm ở những mô hình thực sự được người kiểm tra.',
        'Manual test applies immediately':
          'Thay đổi ở tab này có hiệu lực ngay. Không cần lưu.',
        'Manual test image missing': 'Thiếu tệp ảnh',
        'Manual test orphan': 'Không còn trong cấu hình',
      },
    },
  },
});
