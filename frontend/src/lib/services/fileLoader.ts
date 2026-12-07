import { CancelFreeTextCategories, ClearPreviewCache, InspectFile, SelectFile } from '../api/wails';
import { appState } from '../stores/appState.svelte';
import { tableState } from '../stores/tableState.svelte';

function formatFileSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '';
  if (bytes < 1024) return `${bytes} Б`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} КБ`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} МБ`;
}

let loadSequence = 0;

/**
 * Loads and inspects a file, updating appState and tableState accordingly.
 */
export async function loadFile(path: string, size?: number): Promise<boolean> {
  if (!path) return false;
  const loadId = ++loadSequence;
  await CancelFreeTextCategories().catch(() => {});
  if (loadId !== loadSequence) return false;

  const fileName = path.split('/').pop()?.split('\\').pop() || 'файл';
  const sizeStr = size ? formatFileSize(size) : '';

  appState.startFileLoading(
    fileName,
    'Чтение документа и первичный поиск ПДн (152-ФЗ)...',
    sizeStr
  );
  appState.showToast(`Загрузка «${fileName}»... Идёт первичный поиск ПДн`, 'info');

  try {
    const info = await InspectFile(path);
    if (loadId !== loadSequence) {
      return false;
    }
    if (!info) {
      appState.showToast('Не удалось получить информацию о файле', 'error');
      return false;
    }

    appState.setFilePath(path);
    appState.setFileInfo(info);

    // Reset table state for new file
    tableState.reset();

    // Initialize rows for table mode
    if (info.fileType === 'table') {
      if (info.sheets && info.sheets.length > 0 && info.sheets[0]) {
        tableState.setActiveSheet(0);
        tableState.setPreviewRows(info.sheets[0].previewRows || info.previewRows || []);
      } else {
        tableState.setPreviewRows(info.previewRows || []);
      }
    }

    const entityCount = info.entities ? info.entities.length : 0;
    appState.showToast(`Файл «${info.name}» загружен. Найдено категорий ПДн: ${entityCount}`, 'success');
    return true;
  } catch (err) {
    if (loadId !== loadSequence) return false;
    console.error('Error loading file:', err);
    appState.showToast(`Ошибка открытия файла: ${err}`, 'error');
    return false;
  } finally {
    if (loadId === loadSequence) {
      appState.finishFileLoading();
    }
  }
}

/**
 * Opens native file chooser dialog and loads the selected file.
 */
export async function selectAndLoadFile(): Promise<boolean> {
  try {
    const selected = await SelectFile();
    if (selected) {
      return await loadFile(selected);
    }
    return false;
  } catch (err) {
    console.error('Error selecting file:', err);
    appState.showToast(`Ошибка диалога выбора файла: ${err}`, 'error');
    return false;
  }
}

/**
 * Resets current file state and table state, returning to empty dropzone.
 * Also abandons a load still in progress, so its result never appears.
 */
export function clearCurrentFile(): void {
  loadSequence++;
  CancelFreeTextCategories().catch(() => {});
  ClearPreviewCache().catch(() => {});
  appState.reset();
  tableState.reset();
}

