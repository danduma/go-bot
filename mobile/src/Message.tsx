import { AppCard } from './AppCard'
import { CardView } from './cards/CardView'
import { useLocale } from './locale'
import { Fragment, memo, useState, type ComponentRef, type ReactNode } from 'react'
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native'
import { MarkdownText } from './MarkdownText'
import { useMentionable } from './topics/DraftTags'
import { activityLine } from '../../frontend/src/chat/activity'
import type { ChatMark, MessageLink as Link, OfferedReplies } from '../../frontend/src/chat/marks'
import { MessageLink, Quote, Reaction, UpdatedLink, type MessageUpdate } from './MessageParts'
import { useRequestPlace } from './cards/requests'
import { Replies } from './Replies'
import { splitReplies } from '../../frontend/src/chat/replies'
import { ChatVideo } from './ChatVideo'
import { ChevronDown, CircleAlert, CircleCheck, CircleX, Ellipsis } from 'lucide-react-native'
import { groupDisplaySections, messageBlocksForDisplay, type Message as Item, type ToolBlock, type Transcript } from '../../frontend/src/chat/transcript'
import { Controller } from './api'
import { FileTile, Images, ImageTools, type Preview } from './MessageMedia'
export type { Preview } from './MessageMedia'
import { accent, edge, Hint, ink, muted, s, userBubble } from './messageTheme'
import { chatCardSurface } from './chatAppearance'

/** One bot answers in each chat, and the header shows it, so messages carry no picture or name. */
export function MessageLayout({ user, bubble, children }: { user?: boolean; bubble?: boolean; children: ReactNode }) {
  return <View style={[styles.message, user && { alignItems: 'flex-end' }]}>
    <View style={[styles.content, user ? styles.bubble : bubble && styles.assistantBubble]}>{children}</View>
  </View>
}

type MessageContentProps = { api: Controller; fileBase?: string; id: string; message: Item; results: Transcript['toolResults']; openImage: (image: Preview) => void; inlineAnchors?: ReadonlySet<string>; renderInline?: (after: string) => ReactNode; onOpenApp: (id: string) => void }

/** `place` is the saved ID of a message. One that is still arriving has none, and nothing can be put on it. */
type MessageViewProps = MessageContentProps & {
  place?: string; mark?: ChatMark & { updated?: MessageUpdate }; offer?: OfferedReplies; busy?: boolean; screenReader: boolean
  frame: (messageId: string, view: ComponentRef<typeof View> | null) => void
  react: (messageId: string, emoji: string) => void; act: (message: Item, messageId: string) => void; choose: (text: string, tapped: number) => void
  /** Opens the chat that a message is about. */
  openLink: (link: Link) => void
  /** Shows the message that corrects this one. */
  openUpdate: (update: MessageUpdate) => void
}

export const MessageView = memo(function MessageView({ place, mark, offer, busy, screenReader, frame, react, act, choose, openLink, openUpdate, ...props }: MessageViewProps) {
  const { t } = useLocale(), placed = useRequestPlace(place)
  const { message } = props
  if (message.role === 'notice') return <View style={styles.notice}><Hint>{message.blocks.map(block => block.type === 'text' ? t(block.text) : '').join(' ')}</Hint></View>
  const user = message.role === 'user'
  const emoji = user ? mark?.kami : mark?.user
  const open = place ? () => act(message, place) : undefined
  // Not one element for a screen reader, which would hide the links and buttons inside.
  return <Pressable ref={!user && place ? view => frame(place, view) : undefined} onLayout={placed} accessible={false} onLongPress={open} style={{ gap: 6 }}>
    <MessageLayout user={user}>
      {message.replyTo && <Quote quote={message.replyTo} />}
      <MessageContent {...props} />
    </MessageLayout>
    {mark?.updated && <UpdatedLink update={mark.updated} open={openUpdate} />}
    {mark?.link && <MessageLink link={mark.link} open={openLink} />}
    {offer && <Replies offer={offer} disabled={busy} choose={text => choose(text, performance.now())} />}
    {(!!emoji || screenReader && open) && <View style={[styles.footer, user && { alignSelf: 'flex-end' }]}>
      {!!emoji && <Reaction emoji={emoji} remove={!user && place ? () => react(place, emoji) : undefined} />}
      {screenReader && open && <Pressable accessibilityRole="button" accessibilityLabel={t('Message actions')} onPress={open} style={styles.more}><Ellipsis size={18} color={muted} /></Pressable>}
    </View>}
  </Pressable>
})

export function MessageContent({ api, id, message, results, openImage, onOpenApp, inlineAnchors, renderInline, fileBase }: MessageContentProps) {
  const { t } = useLocale()
  return <>{groupDisplaySections(messageBlocksForDisplay(message), results, inlineAnchors).map(section => <Fragment key={section.key}>{section.blocks.map(block => {
        if (block.type === 'app') return <AppCard key={block.id} app={block.app} onOpen={onOpenApp} />
        if (block.type === 'card') return <CardView key={block.id} callId={block.callId} card={block.card} api={api} />
        if (block.type === 'text') return <View key={block.id}>{message.role === 'assistant' ? <MarkdownText text={splitReplies(block.text).text} /> : <OwnText text={block.text} />}</View>
        if (block.type === 'video') return block.file.source === 'presented' && <ChatVideo key={block.id} api={api} sessionId={id} fileBase={fileBase} path={block.file.path} name={block.name} description={block.description} />
        if (block.type === 'file') {
          const delivery = block.file.source === 'presented'
            ? { account: api.profile.account, path: block.file.path }
            : undefined
          return <FileTile key={block.id} delivery={delivery} preview={{ uri: api.fileURL(id, block.file, block.name,fileBase), headers: api.headers, name: block.name || t('附件') }} />
        }
        if (block.type === 'tool') return <Tools key={block.id} tools={[block]} results={results} />
        if (block.type === 'tool-group') return <Tools key={block.id} tools={block.tools} results={results} />
        if (block.type === 'image-tools') return <ImageTools fileBase={fileBase} key={block.id} tools={block.tools} images={block.images} results={results} api={api} sessionId={id} openImage={openImage} />
        return <Images fileBase={fileBase} key={block.id} images={block.images} api={api} sessionId={id} openImage={openImage} />
      })}{renderInline?.(section.after)}</Fragment>)}
  </>
}

/** What the owner wrote, with the topics and apps that it names marked. */
function OwnText({ text }: { text: string }) {
  const mentions = useMentionable()
  return <MarkdownText text={text} mentions={text.includes('@') ? mentions : undefined} />
}

function Tools({ tools, results }: { tools: ToolBlock[]; results: Transcript['toolResults'] }) {
  const { t } = useLocale()
  const [expanded, setExpanded] = useState(false)
  const { text, running, issues } = activityLine(tools, results, t)
  return <View style={styles.tools}>
    <Pressable accessibilityRole="button" accessibilityState={{ expanded }} style={styles.toolHeader} onPress={() => setExpanded(old => !old)}>
      {running && <ActivityIndicator size="small" color={muted} />}
      <Text numberOfLines={1} style={[s.meta, { flexShrink: 1 }]}>{text}</Text>
      {!running && issues > 0 && <CircleAlert accessibilityLabel={t('{count} interrupted', { count: issues })} color="#9d5e5b" size={15} />}
      <ChevronDown color={muted} size={16} style={{ transform: [{ rotate: expanded ? '180deg' : '0deg' }] }} />
    </Pressable>
    {expanded && tools.map(tool => {
      const result = results[tool.callId]
      return <View key={tool.id} style={styles.toolRow}>
        {result?.status === 'succeeded' ? <CircleCheck size={15} color={accent} /> : result?.status ? <CircleX size={15} color="#9d5e5b" /> : <ActivityIndicator size="small" color={accent} />}
        <Text selectable style={[s.caption, { flex: 1 }]}>{tool.name}{result?.code ? ' · ' + result.code : ''}</Text>
      </View>
    })}
  </View>
}

const styles = StyleSheet.create({
  notice: { alignItems: 'center', paddingVertical: 8 },
  message: { gap: 4 },
  content: { flexShrink: 1, minWidth: 0, gap: 8 },
  bubble: { maxWidth: '83%', borderRadius: 20, backgroundColor: userBubble, paddingHorizontal: 14, paddingVertical: 6 },
  assistantBubble: { ...chatCardSurface, alignSelf: 'flex-start', maxWidth: '90%', paddingHorizontal: 14, paddingVertical: 6 },
  footer: { flexDirection: 'row', alignItems: 'center', gap: 6 },
  more: { width: 44, height: 44, alignItems: 'center', justifyContent: 'center' },
  tools: { alignSelf: 'stretch' },
  toolHeader: { minHeight: 44, flexDirection: 'row', alignItems: 'center', gap: 7 },
  toolRow: { minHeight: 38, paddingHorizontal: 12, flexDirection: 'row', alignItems: 'center', gap: 8, borderTopColor: edge, borderTopWidth: StyleSheet.hairlineWidth },
})
