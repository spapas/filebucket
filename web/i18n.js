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
