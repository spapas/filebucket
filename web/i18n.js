"use strict";

// UI translations. Add a language here and it appears in the header picker.
const i18n = (() => {
  const KEY = "filebucket.lang";

  const LANGS = [
    { code: "en", name: "English" },
    { code: "el", name: "Ελληνικά" },
    { code: "de", name: "Deutsch" },
    { code: "fr", name: "Français" },
    { code: "es", name: "Español" },
    { code: "it", name: "Italiano" },
    { code: "pt", name: "Português" },
    { code: "ru", name: "Русский" },
    { code: "zh", name: "中文" },
    { code: "ja", name: "日本語" },
  ];

  const DICT = {
    en: {
      searchPlaceholder: "Search files…",
      newFolder: "New folder",
      upload: "Upload",
      colName: "Name",
      colSize: "Size",
      colModified: "Modified",
      empty: "Empty folder. Drop files here to upload.",
      back: "← Back",
      preview: "Preview",
      closePreview: "Close preview",
      save: "Save",
      saved: "Saved",
      drop: "Drop to upload",
      rename: "Rename",
      del: "Delete",
      edit: "Edit",
      open: "Open",
      download: "Download",
      root: "root",
      newNamePrompt: "New name:",
      deleteConfirm: "Delete {path}?",
      folderPrompt: "Folder name:",
      uploading: "Uploading {n} file(s)…",
      discardConfirm: "Discard unsaved changes?",
      search: "Search",
      hits: "{n} hit(s)",
      language: "Language",
      theme: "Theme", gridView: "Grid", listView: "List", sort: "Sort",
      trash: "Trash", emptyTrash: "Empty trash", trashEmpty: "Trash is empty.",
      restore: "Restore", purge: "Delete forever", deleted: "Deleted",
      movedToTrash: "Moved to trash", purgeConfirm: "Delete {path} permanently?",
      emptyTrashConfirm: "Delete all trash permanently?", noHits: "No matches.",
      selectedCount: "{n} selected", clear: "Clear",
      deleteSelectedConfirm: "Delete {n} selected item(s)?",
      overwriteConfirm: "Overwrite existing file(s): {names}?",
      uploadProgress: "Uploading… {n}%",
      conflictConfirm: "File changed on disk. Overwrite anyway?",
      draftRestore: "Restore unsaved draft?",
      errBadPath: "Bad path", errNotFound: "Not found", errExists: "Already exists",
      errTooBig: "Too big", errBadType: "Not a text file", errConflict: "File changed",
      errReadOnly: "Read only", errForbidden: "Forbidden", errInternal: "Internal error",
    },
    el: {
      searchPlaceholder: "Αναζήτηση αρχείων…",
      newFolder: "Νέος φάκελος",
      upload: "Μεταφόρτωση",
      colName: "Όνομα",
      colSize: "Μέγεθος",
      colModified: "Τροποποίηση",
      empty: "Κενός φάκελος. Σύρετε αρχεία εδώ για μεταφόρτωση.",
      back: "← Πίσω",
      preview: "Προεπισκόπηση",
      closePreview: "Κλείσιμο προεπισκόπησης",
      save: "Αποθήκευση",
      saved: "Αποθηκεύτηκε",
      drop: "Σύρετε για μεταφόρτωση",
      rename: "Μετονομασία",
      del: "Διαγραφή",
      edit: "Επεξεργασία",
      open: "Άνοιγμα",
      download: "Λήψη",
      root: "ρίζα",
      newNamePrompt: "Νέο όνομα:",
      deleteConfirm: "Διαγραφή {path};",
      folderPrompt: "Όνομα φακέλου:",
      uploading: "Μεταφόρτωση {n} αρχείων…",
      discardConfirm: "Να απορριφθούν οι μη αποθηκευμένες αλλαγές;",
      search: "Αναζήτηση",
      hits: "{n} αποτέλεσμα(τα)",
      language: "Γλώσσα",
      theme: "Θέμα", gridView: "Πλέγμα", listView: "Λίστα", sort: "Ταξινόμηση",
      trash: "Κάδος", emptyTrash: "Άδειασμα κάδου", trashEmpty: "Ο κάδος είναι άδειος.",
      restore: "Επαναφορά", purge: "Οριστική διαγραφή", deleted: "Διαγράφηκε",
      movedToTrash: "Μεταφέρθηκε στον κάδο", purgeConfirm: "Οριστική διαγραφή {path};",
      emptyTrashConfirm: "Οριστική διαγραφή όλων των στοιχείων του κάδου;", noHits: "Δεν βρέθηκαν αποτελέσματα.",
      selectedCount: "{n} επιλεγμένα", clear: "Καθαρισμός",
      deleteSelectedConfirm: "Διαγραφή {n} επιλεγμένων;",
      overwriteConfirm: "Αντικατάσταση υπαρχόντων αρχείων: {names};",
      uploadProgress: "Μεταφόρτωση… {n}%",
      conflictConfirm: "Το αρχείο άλλαξε στον δίσκο. Να αντικατασταθεί;",
      draftRestore: "Επαναφορά μη αποθηκευμένου προσχεδίου;",
      errBadPath: "Λάθος διαδρομή", errNotFound: "Δεν βρέθηκε", errExists: "Υπάρχει ήδη",
      errTooBig: "Πολύ μεγάλο", errBadType: "Δεν είναι αρχείο κειμένου", errConflict: "Το αρχείο άλλαξε",
      errReadOnly: "Μόνο ανάγνωση", errForbidden: "Απαγορεύεται", errInternal: "Εσωτερικό σφάλμα",
    },
    de: {
      searchPlaceholder: "Dateien suchen…",
      newFolder: "Neuer Ordner",
      upload: "Hochladen",
      colName: "Name",
      colSize: "Größe",
      colModified: "Geändert",
      empty: "Leerer Ordner. Dateien hierher ziehen zum Hochladen.",
      back: "← Zurück",
      preview: "Vorschau",
      closePreview: "Vorschau schließen",
      save: "Speichern",
      saved: "Gespeichert",
      drop: "Zum Hochladen ablegen",
      rename: "Umbenennen",
      del: "Löschen",
      edit: "Bearbeiten",
      open: "Öffnen",
      download: "Herunterladen",
      root: "Stamm",
      newNamePrompt: "Neuer Name:",
      deleteConfirm: "{path} löschen?",
      folderPrompt: "Ordnername:",
      uploading: "{n} Datei(en) werden hochgeladen…",
      discardConfirm: "Nicht gespeicherte Änderungen verwerfen?",
      search: "Suche",
      hits: "{n} Treffer",
      language: "Sprache",
      theme: "Design", gridView: "Raster", listView: "Liste", sort: "Sortieren",
      trash: "Papierkorb", emptyTrash: "Papierkorb leeren", trashEmpty: "Papierkorb ist leer.",
      restore: "Wiederherstellen", purge: "Endgültig löschen", deleted: "Gelöscht",
      movedToTrash: "In den Papierkorb verschoben", purgeConfirm: "{path} endgültig löschen?",
      emptyTrashConfirm: "Gesamten Papierkorb endgültig löschen?", noHits: "Keine Treffer.",
      selectedCount: "{n} ausgewählt", clear: "Leeren",
      deleteSelectedConfirm: "{n} ausgewählte Element(e) löschen?",
      overwriteConfirm: "Vorhandene Datei(en) überschreiben: {names}?",
      uploadProgress: "Hochladen… {n}%",
      conflictConfirm: "Die Datei wurde auf dem Datenträger geändert. Trotzdem überschreiben?",
      draftRestore: "Nicht gespeicherten Entwurf wiederherstellen?",
      errBadPath: "Ungültiger Pfad", errNotFound: "Nicht gefunden", errExists: "Existiert bereits",
      errTooBig: "Zu groß", errBadType: "Keine Textdatei", errConflict: "Datei geändert",
      errReadOnly: "Nur lesen", errForbidden: "Verboten", errInternal: "Interner Fehler",
    },
    fr: {
      searchPlaceholder: "Rechercher des fichiers…",
      newFolder: "Nouveau dossier",
      upload: "Téléverser",
      colName: "Nom",
      colSize: "Taille",
      colModified: "Modifié",
      empty: "Dossier vide. Déposez des fichiers ici pour les téléverser.",
      back: "← Retour",
      preview: "Aperçu",
      closePreview: "Fermer l'aperçu",
      save: "Enregistrer",
      saved: "Enregistré",
      drop: "Déposez pour téléverser",
      rename: "Renommer",
      del: "Supprimer",
      edit: "Modifier",
      open: "Ouvrir",
      download: "Télécharger",
      root: "racine",
      newNamePrompt: "Nouveau nom :",
      deleteConfirm: "Supprimer {path} ?",
      folderPrompt: "Nom du dossier :",
      uploading: "Téléversement de {n} fichier(s)…",
      discardConfirm: "Abandonner les modifications non enregistrées ?",
      search: "Recherche",
      hits: "{n} résultat(s)",
      language: "Langue",
      theme: "Thème", gridView: "Grille", listView: "Liste", sort: "Trier",
      trash: "Corbeille", emptyTrash: "Vider la corbeille", trashEmpty: "La corbeille est vide.",
      restore: "Restaurer", purge: "Supprimer définitivement", deleted: "Supprimé",
      movedToTrash: "Déplacé dans la corbeille", purgeConfirm: "Supprimer définitivement {path} ?",
      emptyTrashConfirm: "Supprimer définitivement toute la corbeille ?", noHits: "Aucun résultat.",
      selectedCount: "{n} sélectionné(s)", clear: "Effacer",
      deleteSelectedConfirm: "Supprimer {n} élément(s) sélectionné(s) ?",
      overwriteConfirm: "Écraser le(s) fichier(s) existant(s) : {names} ?",
      uploadProgress: "Téléversement… {n}%",
      conflictConfirm: "Le fichier a changé sur le disque. Écraser quand même ?",
      draftRestore: "Restaurer le brouillon non enregistré ?",
      errBadPath: "Chemin invalide", errNotFound: "Introuvable", errExists: "Existe déjà",
      errTooBig: "Trop volumineux", errBadType: "Pas un fichier texte", errConflict: "Fichier modifié",
      errReadOnly: "Lecture seule", errForbidden: "Interdit", errInternal: "Erreur interne",
    },
    es: {
      searchPlaceholder: "Buscar archivos…",
      newFolder: "Nueva carpeta",
      upload: "Subir",
      colName: "Nombre",
      colSize: "Tamaño",
      colModified: "Modificado",
      empty: "Carpeta vacía. Arrastra archivos aquí para subirlos.",
      back: "← Volver",
      preview: "Vista previa",
      closePreview: "Cerrar vista previa",
      save: "Guardar",
      saved: "Guardado",
      drop: "Suelta para subir",
      rename: "Renombrar",
      del: "Eliminar",
      edit: "Editar",
      open: "Abrir",
      download: "Descargar",
      root: "raíz",
      newNamePrompt: "Nuevo nombre:",
      deleteConfirm: "¿Eliminar {path}?",
      folderPrompt: "Nombre de la carpeta:",
      uploading: "Subiendo {n} archivo(s)…",
      discardConfirm: "¿Descartar los cambios sin guardar?",
      search: "Búsqueda",
      hits: "{n} resultado(s)",
      language: "Idioma",
      theme: "Tema", gridView: "Cuadrícula", listView: "Lista", sort: "Ordenar",
      trash: "Papelera", emptyTrash: "Vaciar papelera", trashEmpty: "La papelera está vacía.",
      restore: "Restaurar", purge: "Eliminar permanente", deleted: "Eliminado",
      movedToTrash: "Movido a la papelera", purgeConfirm: "¿Eliminar {path} permanentemente?",
      emptyTrashConfirm: "¿Eliminar permanentemente toda la papelera?", noHits: "Sin resultados.",
      selectedCount: "{n} seleccionado(s)", clear: "Limpiar",
      deleteSelectedConfirm: "¿Eliminar {n} elemento(s) seleccionado(s)?",
      overwriteConfirm: "¿Sobrescribir archivo(s) existente(s): {names}?",
      uploadProgress: "Subiendo… {n}%",
      conflictConfirm: "El archivo cambió en el disco. ¿Sobrescribir de todos modos?",
      draftRestore: "¿Restaurar borrador sin guardar?",
      errBadPath: "Ruta no válida", errNotFound: "No encontrado", errExists: "Ya existe",
      errTooBig: "Demasiado grande", errBadType: "No es un archivo de texto", errConflict: "Archivo modificado",
      errReadOnly: "Solo lectura", errForbidden: "Prohibido", errInternal: "Error interno",
    },
    it: {
      searchPlaceholder: "Cerca file…",
      newFolder: "Nuova cartella",
      upload: "Carica",
      colName: "Nome",
      colSize: "Dimensione",
      colModified: "Modificato",
      empty: "Cartella vuota. Trascina i file qui per caricarli.",
      back: "← Indietro",
      preview: "Anteprima",
      closePreview: "Chiudi anteprima",
      save: "Salva",
      saved: "Salvato",
      drop: "Trascina per caricare",
      rename: "Rinomina",
      del: "Elimina",
      edit: "Modifica",
      open: "Apri",
      download: "Scarica",
      root: "radice",
      newNamePrompt: "Nuovo nome:",
      deleteConfirm: "Eliminare {path}?",
      folderPrompt: "Nome cartella:",
      uploading: "Caricamento di {n} file…",
      discardConfirm: "Scartare le modifiche non salvate?",
      search: "Ricerca",
      hits: "{n} risultato/i",
      language: "Lingua",
      theme: "Tema", gridView: "Griglia", listView: "Elenco", sort: "Ordina",
      trash: "Cestino", emptyTrash: "Svuota cestino", trashEmpty: "Il cestino è vuoto.",
      restore: "Ripristina", purge: "Elimina definitivamente", deleted: "Eliminato",
      movedToTrash: "Spostato nel cestino", purgeConfirm: "Eliminare {path} definitivamente?",
      emptyTrashConfirm: "Eliminare definitivamente tutto il cestino?", noHits: "Nessun risultato.",
      selectedCount: "{n} selezionato/i", clear: "Pulisci",
      deleteSelectedConfirm: "Eliminare {n} elemento/i selezionato/i?",
      overwriteConfirm: "Sovrascrivere il/i file esistente/i: {names}?",
      uploadProgress: "Caricamento… {n}%",
      conflictConfirm: "Il file è cambiato su disco. Sovrascrivere comunque?",
      draftRestore: "Ripristinare la bozza non salvata?",
      errBadPath: "Percorso non valido", errNotFound: "Non trovato", errExists: "Esiste già",
      errTooBig: "Troppo grande", errBadType: "Non è un file di testo", errConflict: "File modificato",
      errReadOnly: "Solo lettura", errForbidden: "Vietato", errInternal: "Errore interno",
    },
    pt: {
      searchPlaceholder: "Pesquisar arquivos…",
      newFolder: "Nova pasta",
      upload: "Enviar",
      colName: "Nome",
      colSize: "Tamanho",
      colModified: "Modificado",
      empty: "Pasta vazia. Solte arquivos aqui para enviar.",
      back: "← Voltar",
      preview: "Visualizar",
      closePreview: "Fechar visualização",
      save: "Salvar",
      saved: "Salvo",
      drop: "Solte para enviar",
      rename: "Renomear",
      del: "Excluir",
      edit: "Editar",
      open: "Abrir",
      download: "Baixar",
      root: "raiz",
      newNamePrompt: "Novo nome:",
      deleteConfirm: "Excluir {path}?",
      folderPrompt: "Nome da pasta:",
      uploading: "Enviando {n} arquivo(s)…",
      discardConfirm: "Descartar alterações não salvas?",
      search: "Pesquisa",
      hits: "{n} resultado(s)",
      language: "Idioma",
      theme: "Tema", gridView: "Grade", listView: "Lista", sort: "Ordenar",
      trash: "Lixeira", emptyTrash: "Esvaziar lixeira", trashEmpty: "A lixeira está vazia.",
      restore: "Restaurar", purge: "Excluir permanentemente", deleted: "Excluído",
      movedToTrash: "Movido para a lixeira", purgeConfirm: "Excluir {path} permanentemente?",
      emptyTrashConfirm: "Excluir permanentemente toda a lixeira?", noHits: "Nenhum resultado.",
      selectedCount: "{n} selecionado(s)", clear: "Limpar",
      deleteSelectedConfirm: "Excluir {n} item(ns) selecionado(s)?",
      overwriteConfirm: "Substituir arquivo(s) existente(s): {names}?",
      uploadProgress: "Enviando… {n}%",
      conflictConfirm: "O arquivo mudou no disco. Substituir mesmo assim?",
      draftRestore: "Restaurar rascunho não salvo?",
      errBadPath: "Caminho inválido", errNotFound: "Não encontrado", errExists: "Já existe",
      errTooBig: "Muito grande", errBadType: "Não é um arquivo de texto", errConflict: "Arquivo alterado",
      errReadOnly: "Somente leitura", errForbidden: "Proibido", errInternal: "Erro interno",
    },
    ru: {
      searchPlaceholder: "Поиск файлов…",
      newFolder: "Новая папка",
      upload: "Загрузить",
      colName: "Имя",
      colSize: "Размер",
      colModified: "Изменён",
      empty: "Папка пуста. Перетащите файлы сюда для загрузки.",
      back: "← Назад",
      preview: "Просмотр",
      closePreview: "Закрыть просмотр",
      save: "Сохранить",
      saved: "Сохранено",
      drop: "Перетащите для загрузки",
      rename: "Переименовать",
      del: "Удалить",
      edit: "Редактировать",
      open: "Открыть",
      download: "Скачать",
      root: "корень",
      newNamePrompt: "Новое имя:",
      deleteConfirm: "Удалить {path}?",
      folderPrompt: "Имя папки:",
      uploading: "Загрузка файлов: {n}…",
      discardConfirm: "Отменить несохранённые изменения?",
      search: "Поиск",
      hits: "Найдено: {n}",
      language: "Язык",
      theme: "Тема", gridView: "Сетка", listView: "Список", sort: "Сортировка",
      trash: "Корзина", emptyTrash: "Очистить корзину", trashEmpty: "Корзина пуста.",
      restore: "Восстановить", purge: "Удалить навсегда", deleted: "Удалено",
      movedToTrash: "Перемещено в корзину", purgeConfirm: "Удалить {path} навсегда?",
      emptyTrashConfirm: "Удалить всё содержимое корзины навсегда?", noHits: "Совпадений нет.",
      selectedCount: "Выбрано: {n}", clear: "Очистить",
      deleteSelectedConfirm: "Удалить выбранные элементы: {n}?",
      overwriteConfirm: "Перезаписать существующие файлы: {names}?",
      uploadProgress: "Загрузка… {n}%",
      conflictConfirm: "Файл изменился на диске. Перезаписать?",
      draftRestore: "Восстановить несохранённый черновик?",
      errBadPath: "Неверный путь", errNotFound: "Не найдено", errExists: "Уже существует",
      errTooBig: "Слишком большой", errBadType: "Не текстовый файл", errConflict: "Файл изменён",
      errReadOnly: "Только чтение", errForbidden: "Запрещено", errInternal: "Внутренняя ошибка",
    },
    zh: {
      searchPlaceholder: "搜索文件…",
      newFolder: "新建文件夹",
      upload: "上传",
      colName: "名称",
      colSize: "大小",
      colModified: "修改时间",
      empty: "空文件夹。将文件拖放到此处即可上传。",
      back: "← 返回",
      preview: "预览",
      closePreview: "关闭预览",
      save: "保存",
      saved: "已保存",
      drop: "拖放到此处上传",
      rename: "重命名",
      del: "删除",
      edit: "编辑",
      open: "打开",
      download: "下载",
      root: "根目录",
      newNamePrompt: "新名称：",
      deleteConfirm: "删除 {path}？",
      folderPrompt: "文件夹名称：",
      uploading: "正在上传 {n} 个文件…",
      discardConfirm: "放弃未保存的更改？",
      search: "搜索",
      hits: "找到 {n} 个结果",
      language: "语言",
      theme: "主题", gridView: "网格", listView: "列表", sort: "排序",
      trash: "回收站", emptyTrash: "清空回收站", trashEmpty: "回收站是空的。",
      restore: "恢复", purge: "永久删除", deleted: "删除时间",
      movedToTrash: "已移至回收站", purgeConfirm: "永久删除 {path}？",
      emptyTrashConfirm: "永久删除回收站中的所有内容？", noHits: "没有匹配项。",
      selectedCount: "已选择 {n} 个", clear: "清除",
      deleteSelectedConfirm: "删除选中的 {n} 项？",
      overwriteConfirm: "覆盖现有文件：{names}？",
      uploadProgress: "正在上传… {n}%",
      conflictConfirm: "磁盘上的文件已更改。仍要覆盖吗？",
      draftRestore: "恢复未保存的草稿？",
      errBadPath: "路径无效", errNotFound: "未找到", errExists: "已存在",
      errTooBig: "太大", errBadType: "不是文本文件", errConflict: "文件已更改",
      errReadOnly: "只读", errForbidden: "禁止", errInternal: "内部错误",
    },
    ja: {
      searchPlaceholder: "ファイルを検索…",
      newFolder: "新しいフォルダー",
      upload: "アップロード",
      colName: "名前",
      colSize: "サイズ",
      colModified: "更新日時",
      empty: "空のフォルダーです。ここにファイルをドロップしてアップロードします。",
      back: "← 戻る",
      preview: "プレビュー",
      closePreview: "プレビューを閉じる",
      save: "保存",
      saved: "保存しました",
      drop: "ドロップしてアップロード",
      rename: "名前を変更",
      del: "削除",
      edit: "編集",
      open: "開く",
      download: "ダウンロード",
      root: "ルート",
      newNamePrompt: "新しい名前：",
      deleteConfirm: "{path} を削除しますか？",
      folderPrompt: "フォルダー名：",
      uploading: "{n} 個のファイルをアップロード中…",
      discardConfirm: "未保存の変更を破棄しますか？",
      search: "検索",
      hits: "{n} 件の結果",
      language: "言語",
      theme: "テーマ", gridView: "グリッド", listView: "リスト", sort: "並び替え",
      trash: "ゴミ箱", emptyTrash: "ゴミ箱を空にする", trashEmpty: "ゴミ箱は空です。",
      restore: "復元", purge: "完全に削除", deleted: "削除日時",
      movedToTrash: "ゴミ箱に移動しました", purgeConfirm: "{path} を完全に削除しますか？",
      emptyTrashConfirm: "ゴミ箱内のすべてを完全に削除しますか？", noHits: "一致するものはありません。",
      selectedCount: "{n} 件選択中", clear: "クリア",
      deleteSelectedConfirm: "選択した {n} 件を削除しますか？",
      overwriteConfirm: "既存のファイルを上書きしますか：{names}？",
      uploadProgress: "アップロード中… {n}%",
      conflictConfirm: "ディスク上のファイルが変更されました。上書きしますか？",
      draftRestore: "未保存の下書きを復元しますか？",
      errBadPath: "無効なパス", errNotFound: "見つかりません", errExists: "既に存在します",
      errTooBig: "大きすぎます", errBadType: "テキストファイルではありません", errConflict: "ファイルが変更されました",
      errReadOnly: "読み取り専用", errForbidden: "禁止されています", errInternal: "内部エラー",
    },
  };

  let lang = detect();

  function detect() {
    try {
      const saved = localStorage.getItem(KEY);
      if (saved && DICT[saved]) {
        return saved;
      }
    } catch (_) {
      // Private mode can block storage; fall back to browser language.
    }
    const wanted = navigator.languages || [navigator.language || "en"];
    for (const raw of wanted) {
      const code = String(raw).toLowerCase();
      if (DICT[code]) {
        return code;
      }
      const base = code.split("-")[0];
      if (DICT[base]) {
        return base;
      }
    }
    return "en";
  }

  function t(key, vars) {
    let s = (DICT[lang] && DICT[lang][key]) || DICT.en[key] || key;
    if (vars) {
      for (const [name, value] of Object.entries(vars)) {
        s = s.split("{" + name + "}").join(String(value));
      }
    }
    return s;
  }

  function apply() {
    document.documentElement.lang = lang;
    document.querySelectorAll("[data-i18n]").forEach((el) => {
      el.textContent = t(el.dataset.i18n);
    });
    document.querySelectorAll("[data-i18n-placeholder]").forEach((el) => {
      el.placeholder = t(el.dataset.i18nPlaceholder);
    });
    document.querySelectorAll("[data-i18n-title]").forEach((el) => {
      const label = t(el.dataset.i18nTitle);
      el.title = label;
      el.setAttribute("aria-label", label);
    });
    const sel = document.getElementById("lang");
    if (sel) {
      sel.setAttribute("aria-label", t("language"));
      sel.title = t("language");
    }
  }

  function setLang(code) {
    if (!DICT[code]) {
      return;
    }
    lang = code;
    try {
      localStorage.setItem(KEY, code);
    } catch (_) {
      // Ignore storage errors; the choice still holds for this page.
    }
    apply();
  }

  function init(select, onChange) {
    for (const l of LANGS) {
      const opt = document.createElement("option");
      opt.value = l.code;
      opt.textContent = l.name;
      select.append(opt);
    }
    select.value = lang;
    apply();
    select.addEventListener("change", () => {
      setLang(select.value);
      if (onChange) {
        onChange(lang);
      }
    });
  }

  return { t, apply, setLang, init, LANGS, get lang() { return lang; } };
})();

window.i18n = i18n;
