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
  <Modal id="support-modal" labelledby="support-modal-title" describedby="support-modal-desc" onClose={close} class="max-w-sm p-6 gap-4">
    <div class="flex flex-col gap-1">
      <ModalHeader titleId="support-modal-title" title="Поддержка" onClose={close} divider={false} />
      <p id="support-modal-desc" class="text-xs leading-relaxed text-[#78716C]">
        Сообщите об ошибке или предложите улучшение.
      </p>
    </div>

    <!-- Одна подложка на всю ширину: QR лежит на своём белом поле без отдельной рамки. -->
    <div class="flex flex-col items-center gap-2 rounded-lg bg-[#F5F4F0] py-4">
      <div class="w-40 h-40 rounded-md bg-white p-2 flex items-center justify-center">
        {#if link}
          <!-- SVG рисует Go-бэкенд (internal/support.QRSVG): только rect и path, без внешних данных. -->
          <div class="w-full h-full [&>svg]:w-full [&>svg]:h-full" role="img" aria-label="QR-код чата поддержки">
            {@html link.qrSvg}
          </div>
        {:else if loadError}
          <span class="text-xs text-[#78716C] text-center px-2">Не удалось построить QR-код</span>
        {:else}
          <span class="text-xs font-mono text-[#78716C]">Загрузка...</span>
        {/if}
      </div>
      <span class="text-[0.6875rem] text-[#57534E]">Отсканируйте камерой телефона</span>
    </div>

    <div class="flex flex-col gap-2">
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
      <p class="flex items-start gap-1.5 text-[0.6875rem] leading-relaxed text-[#78716C]">
        <Icon name="warning" class="w-3 h-3 mt-[0.2rem] shrink-0" />
        <span class="text-balance">Не присылайте персональные данные, в том числе на скриншотах.</span>
      </p>
    </div>
  </Modal>
{/if}
