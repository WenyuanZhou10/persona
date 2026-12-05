import type { ConversationPhotoRequest, LoadedMessageImage } from '../core/MessageImageGallery';
import { ClientModel } from '../models/ClientModel';
import { AssistantFeedModel } from '../models/AssistantFeed';
import { BoundRow, reconcileBoundRows } from '../models/RowBinding';
import { parseAssistantViewBlocks } from '../models/AssistantView';
import { assistantCardResource } from '../models/AssistantCardLinks';
import { ChatMessage, ResourceRow, Wire } from '../models/Wire';
import { AssistantMessagePart, assistantMessageParts } from '../core/AssistantCardText';
import { AssistantViewCard } from './AssistantViewCard';
import { ConversationMarkdownCache } from '../core/Markdown';
import { ReplyTranslationEntry } from '../models/ReplyTranslationStore';
import { MarkdownText } from './MarkdownText';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';

@ComponentV2
export struct AssistantMessage {
  @Require @Param model: ClientModel;
  @Require @Param feed: AssistantFeedModel;
  @Require @Param message: ChatMessage;
  @Param active: boolean = false;
  @Param streaming: boolean = false;
  @Param workspaceRoot: string = '';
  @Param mediaWidth: number = 0;
  @Param documents: ConversationMarkdownCache | undefined = undefined;
  @Param translation: ReplyTranslationEntry | undefined = undefined;
  @Param translationVersion: number = 0;
  @Event onEditImage: (image: LoadedMessageImage) => void = () => {};
  @Event onPreview: (request: ConversationPhotoRequest) => void = () => {};
  @Event onOpenFile: (path: string) => void = (_path: string) => {};
  @Event onLink: (address: string) => void = () => {};
  @Event onOpenResource: (row: ResourceRow) => void = () => {};
  @Event onQuoteSelection: (text: string) => void = () => {};
  @Event onCreateTodoSelection: (text: string) => void = () => {};
  @Event onReadAloudSelection: (text: string) => void = () => {};
  @Local parts: BoundRow<AssistantMessagePart>[] = [];
  @Local item: Record<string, Object> = {};
  private partsOwner: ClientModel | undefined;
  private partsScope: string = '';
  private sourceText: string = '';
  private partsExtractSlots: boolean = false;

  private displayText(): string {
    const t = this.translation;
    if (t && t.visible) {
      return t.inPlace ? t.translatedMarkdown() : t.bilingualMarkdown();
    }
    return this.message.text;
  }
  private extractsSlots(): boolean {
    const t = this.translation;
    return !!(t && t.visible && !t.inPlace);
  }
  aboutToAppear(): void { this.syncSource(); }
  @Monitor('message', 'model', 'model.profile', 'model.selected', 'translation', 'translationVersion')
  sourceChanged(): void { this.syncSource(); }
  private syncSource(): void {
    const target = this.model.target(), id = this.message.itemId;
    const scope = JSON.stringify([target, id, this.message.ownerTarget]);
    const source = this.displayText();
    const extractSlots = this.extractsSlots();
    if (this.partsOwner === this.model && this.partsScope === scope && this.sourceText === source && this.partsExtractSlots === extractSlots) return;
    const trusted = this.model.selected.kind === 'conversation' && this.message.role === 'assistant' && this.message.ownerTarget === target && !!id;
    this.item = Wire.payload(['id', 'item_id', 'kind', 'role', 'text', 'conversation', 'manager'],
      [id, id, 'text', 'assistant', this.message.text, this.model.selected.id, this.model.profile.manager]);
    const parts = trusted ? assistantMessageParts(source, parseAssistantViewBlocks(id, source), tr('assistant_view_unavailable')) :
      [new AssistantMessagePart('text:0', source)];
    this.parts = reconcileBoundRows(this.parts, parts, (part: AssistantMessagePart) => part.id,
      this.partsOwner, this.model, this.partsScope, scope);
    this.partsOwner = this.model; this.partsScope = scope; this.sourceText = source; this.partsExtractSlots = extractSlots;
  }
  private openResource(address: string): void {
    if (!this.active || this.message.ownerTarget !== this.model.target()) return;
    const row = assistantCardResource(address, this.model.profile.id, this.model.profile.manager, this.model.sessions.concat(this.model.conversations));
    if (!row) { this.model.error = 'assistant_view_invalid_target'; return; }
    if (!row.title) row.title = tr(row.kind === 'todo' ? 'todos' : row.kind === 'knowledge' ? 'knowledge' : row.kind === 'conversation' ? 'main_chat' : 'agents');
    this.onOpenResource(row);
  }
  build() {
    Column({ space: Tokens.gap }) {
      ForEach(this.parts, (part: BoundRow<AssistantMessagePart>, index: number) => {
        if (part.value.cardKey) AssistantViewCard({ model: this.model, feed: this.feed, item: this.item, cardKey: part.value.cardKey,
          active: this.active && this.model.connected, onLink: (address: string) => this.onLink(address), onOpenResource: (address: string) => this.openResource(address) })
        else if (part.value.text) MarkdownText({ streaming:this.streaming && index === this.parts.length - 1, transcript: true, chatReply: true, documents:this.documents, narration:this.message.narration, text: part.value.text, translation:this.translation, extractTranslationSlots:this.extractsSlots(), mediaModel:this.model, mediaActive:this.active, mediaWidth:this.mediaWidth,
          mediaTarget:this.message.ownerTarget, messageId:this.message.id, onPreview:this.onPreview, onEditImage:this.onEditImage, workspaceRoot:this.workspaceRoot, onOpenFile:(path: string) => this.onOpenFile(path), onLink: (address: string) => this.onLink(address),
          onQuoteSelection: (text: string) => this.onQuoteSelection(text), onCreateTodoSelection: (text: string) => this.onCreateTodoSelection(text),
          onReadAloudSelection: (text: string) => this.onReadAloudSelection(text) })
      }, (part: BoundRow<AssistantMessagePart>) => part.key)
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
