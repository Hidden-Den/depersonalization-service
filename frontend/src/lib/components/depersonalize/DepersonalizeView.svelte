<script lang="ts">
  import { appState } from '../../stores/appState.svelte';
  import HeroBanner from './HeroBanner.svelte';
  import SheetTabs from './SheetTabs.svelte';
  import EntityGrid from './EntityGrid.svelte';
  import TableView from './TableView.svelte';
  import TextPreview from './TextPreview.svelte';
  import SaveDialogModal from './SaveDialogModal.svelte';

  let isSaveModalOpen = $state(false);

  function openSaveModal() {
    isSaveModalOpen = true;
  }

  function closeSaveModal() {
    isSaveModalOpen = false;
  }
</script>

<div id="depersonalization-view" class="flex-1 flex flex-col gap-6 pb-12">
  <HeroBanner onOpenSaveModal={openSaveModal} />

  {#if !appState.isFileLoading && appState.currentFileInfo}
    {#if appState.currentFileInfo.sheets && appState.currentFileInfo.sheets.length > 1}
      <SheetTabs />
    {/if}

    <EntityGrid />

    {#if appState.currentFileInfo.fileType === 'table'}
      <TableView />
    {:else if appState.currentFileInfo.fileType === 'text' || appState.currentFileInfo.fileType === 'docx' || appState.currentFileInfo.fileType === 'odt'}
      <TextPreview />
    {:else if appState.currentFileInfo.fileType === 'pdf'}
      {#await import('./PdfPreview.svelte')}
        <div class="bg-white border border-[#E8E7E3] rounded-lg p-8 text-center text-sm text-[#78716C]">
          Загрузка предпросмотра PDF...
        </div>
      {:then { default: PdfPreview }}
        <PdfPreview />
      {:catch err}
        <div class="bg-rose-50 border border-rose-200 rounded-lg p-4 text-sm text-rose-700">
          Не удалось загрузить модуль предпросмотра PDF: {String(err)}
        </div>
      {/await}
    {/if}
  {/if}

  <SaveDialogModal isOpen={isSaveModalOpen} onClose={closeSaveModal} />
</div>
