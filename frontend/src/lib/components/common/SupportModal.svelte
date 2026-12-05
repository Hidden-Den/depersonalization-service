<script lang="ts">
  import { appState } from '../../stores/appState.svelte';
  import { GetSupportLink, OpenSupportLink } from '../../api/wails';
  import { copyToClipboard } from '../../services/clipboard';
  import type { SupportLink } from '../../types/domain';
  import Modal from '../ui/Modal.svelte';
  import ModalHeader from '../ui/ModalHeader.svelte';
  import Icon from '../ui/Icon.svelte';

  let link = $state<SupportLink | null>(null);
  let loadError = $state(false);
  let copied = $state(false);

  // Ссылка и QR не меняются за время работы приложения: загружаем один раз.
  $effect(() => {
    if (appState.showSupportModal && !link) {
      loadError = false;
      GetSupportLink()
        .then((res) => (link = res))
        .catch((err) => {
          console.error('Failed to build support link:', err);
          loadError = true;
        });
    }
  });

  const close = () => appState.closeSupportModal();

  async function openChat() {
    try {
      await OpenSupportLink();
    } catch (err) {
      console.error('Failed to open support link:', err);
      appState.showToast('Не удалось открыть браузер', 'error');
    }
  }

  async function copyLink() {
    if (!link) return;
    if (await copyToClipboard(link.url)) {
      copied = true;
      setTimeout(() => (copied = false), 2000);
      appState.showToast('Ссылка скопирована', 'success');
    } else {
      appState.showToast('Не удалось скопировать ссылку', 'error');
    }
  }
</script>

{#if appState.showSupportModal}
  <Modal id="support-modal" labelledby="support-modal-title" onClose={close} class="max-w-sm p-6 gap-4">
    <ModalHeader titleId="support-modal-title" title="Поддержка" onClose={close} />

    <p class="text-xs leading-relaxed text-[#57534E]">
      Сообщите об ошибке или предложите улучшение. Отсканируйте код телефоном или откройте чат в браузере.
    </p>

    <div class="self-center w-48 h-48 rounded-md border border-[#E8E7E3] bg-white p-1 flex items-center justify-center">
      {#if link}
        <!-- SVG рисует Go-бэкенд (internal/support.QRSVG): только rect и path, без внешних данных. -->
        <div class="w-full h-full [&>svg]:w-full [&>svg]:h-full" role="img" aria-label="QR-код чата поддержки">
          {@html link.qrSvg}
        </div>
      {:else if loadError}
        <span class="text-xs text-[#78716C] text-center px-4">Не удалось построить QR-код</span>
      {:else}
        <span class="text-xs font-mono text-[#78716C]">Загрузка...</span>
      {/if}
    </div>

    <div class="flex items-start gap-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-[0.6875rem] leading-relaxed text-amber-900">
      <Icon name="warning" class="w-3.5 h-3.5 mt-0.5 shrink-0 text-amber-600" />
      <span>Не отправляйте персональные данные: ни в тексте, ни на скриншотах.</span>
    </div>

    <div class="flex items-center gap-2">
      <button
        id="btn-support-open"
        type="button"
        onclick={openChat}
        class="flex-1 h-8 px-4 bg-[#1C1917] hover:bg-[#292524] text-white text-xs font-semibold rounded-md transition cursor-pointer shadow-sm pressable flex items-center justify-center gap-1.5"
      >
        <Icon name="external" class="w-3.5 h-3.5" />
        <span>Открыть чат</span>
      </button>
      <button
        id="btn-support-copy"
        type="button"
        onclick={copyLink}
        disabled={!link}
        class="h-8 w-8 flex items-center justify-center bg-white hover:bg-[#FAF9F5] text-[#57534E] hover:text-[#1C1917] border border-[#E8E7E3] rounded-md shadow-2xs pressable cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
        title="Скопировать ссылку"
        aria-label="Скопировать ссылку"
      >
        <Icon name={copied ? 'check' : 'copy'} class="w-3.5 h-3.5" />
      </button>
    </div>
  </Modal>
{/if}
