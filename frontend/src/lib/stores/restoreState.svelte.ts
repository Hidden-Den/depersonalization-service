import type { FileInfo, KeyFileInfo } from '../types/domain';
import { InspectFile, InspectKeyFile, SelectFile, SelectKeyFile } from '../api/wails';
import { splitPath } from '../utils/path';
import { appState } from './appState.svelte';

const SUPPORTED_EXTS = ['xlsx', 'csv', 'tsv', 'xlsm', 'xlsb', 'xls', 'ods', 'docx', 'odt', 'txt', 'text'];

class RestoreState {
  dataPath = $state<string>('');
  dataInfo = $state<FileInfo | null>(null);
  keyPath = $state<string>('');
  keyInfo = $state<KeyFileInfo | null>(null);
  password = $state<string>('');
  isInspectingKey = $state<boolean>(false);
  isLoadingData = $state<boolean>(false);

  private _pwdDebounce: ReturnType<typeof setTimeout> | null = null;
  private _dataSeq = 0;
  private _keySeq = 0;

  setDataFile(path: string, info: FileInfo | null): void {
    this._dataSeq++;
    this.dataPath = path;
    this.dataInfo = info;
  }

  clearDataFile(): void {
    this._dataSeq++;
    this.dataPath = '';
    this.dataInfo = null;
    this.isLoadingData = false;
  }

  clearKeyFile(): void {
    if (this._pwdDebounce) {
      clearTimeout(this._pwdDebounce);
      this._pwdDebounce = null;
    }
    this._keySeq++;
    this.keyPath = '';
    this.keyInfo = null;
    this.password = '';
    this.isInspectingKey = false;
  }

  clearPassword(expectedKeyPath?: string, expectedPassword?: string): void {
    if (
      expectedKeyPath !== undefined &&
      (this.keyPath !== expectedKeyPath || this.password !== expectedPassword)
    ) {
      return;
    }
    if (this._pwdDebounce) {
      clearTimeout(this._pwdDebounce);
      this._pwdDebounce = null;
    }
    this._keySeq++;
    this.password = '';
    this.keyInfo = null;
    this.isInspectingKey = false;
  }

  setPassword(pwd: string): void {
    this.password = pwd;
    this._keySeq++;
    this.keyInfo = null;
    this.isInspectingKey = false;
    if (this._pwdDebounce) {
      clearTimeout(this._pwdDebounce);
    }
    this._pwdDebounce = setTimeout(() => {
      if (this.keyPath) {
        this.inspectKey();
      }
    }, 300);
  }

  async inspectKeyNow(pwd?: string): Promise<boolean> {
    if (pwd !== undefined) {
      this.password = pwd;
    }
    if (this._pwdDebounce) {
      clearTimeout(this._pwdDebounce);
      this._pwdDebounce = null;
    }
    return await this.inspectKey();
  }

  async loadDataFile(path: string): Promise<boolean> {
    if (!path) return false;
    const ext = splitPath(path).ext;
    if (!SUPPORTED_EXTS.includes(ext)) {
      const supportedList = SUPPORTED_EXTS.map((e) => `.${e}`).join(', ');
      appState.showToast(
        `Пожалуйста, выберите поддерживаемый файл данных (${supportedList})`,
        'warning'
      );
      return false;
    }

    const seq = ++this._dataSeq;
    this.dataPath = path;
    this.isLoadingData = true;
    try {
      const info = await InspectFile(path);
      if (seq !== this._dataSeq) return false;
      this.dataInfo = info;
      return true;
    } catch (err) {
      if (seq !== this._dataSeq) return false;
      console.warn('Could not inspect restore data file:', err);
      this.dataInfo = null;
      return true;
    } finally {
      if (seq === this._dataSeq) {
        this.isLoadingData = false;
      }
    }
  }

  async selectDataFile(): Promise<boolean> {
    try {
      const selected = await SelectFile();
      if (selected) {
        return await this.loadDataFile(selected);
      }
      return false;
    } catch (err) {
      console.error('Failed to select restore data file:', err);
      appState.showToast(`Ошибка при выборе файла данных: ${err}`, 'error');
      return false;
    }
  }

  async loadKeyFile(path: string): Promise<boolean> {
    if (!path) return false;
    this.keyPath = path;
    this.keyInfo = null;
    return await this.inspectKey();
  }

  async selectKeyFile(): Promise<boolean> {
    try {
      const selected = await SelectKeyFile();
      if (selected) {
        return await this.loadKeyFile(selected);
      }
      return false;
    } catch (err) {
      console.error('Failed to select key file:', err);
      appState.showToast(`Ошибка при выборе файла ключа: ${err}`, 'error');
      return false;
    }
  }

  async inspectKey(): Promise<boolean> {
    if (!this.keyPath) return false;
    const seq = ++this._keySeq;
    const targetPath = this.keyPath;
    this.isInspectingKey = true;
    try {
      const kInfo = await InspectKeyFile(targetPath, this.password);
      if (seq !== this._keySeq) return false;
      this.keyInfo = kInfo;
      return !!kInfo?.valid;
    } catch (err) {
      if (seq !== this._keySeq) return false;
      this.keyInfo = {
        path: targetPath,
        originalFileName: '',
        createdAt: '',
        recordsCount: 0,
        valid: false,
        error: String(err)
      };
      return false;
    } finally {
      if (seq === this._keySeq) {
        this.isInspectingKey = false;
      }
    }
  }

  reset(): void {
    if (this._pwdDebounce) {
      clearTimeout(this._pwdDebounce);
      this._pwdDebounce = null;
    }
    this._dataSeq++;
    this._keySeq++;
    this.dataPath = '';
    this.dataInfo = null;
    this.keyPath = '';
    this.keyInfo = null;
    this.password = '';
    this.isInspectingKey = false;
    this.isLoadingData = false;
  }
}

export const restoreState = new RestoreState();
