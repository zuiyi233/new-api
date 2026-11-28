/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { cn } from '@/lib/utils'
import { CodeBlock } from '@/components/ai-elements/code-block'

/** Above this size the source is shown verbatim rather than highlighted. */
const HIGHLIGHT_LIMIT = 192 * 1024

type JavaScriptViewerProps = {
  value: string
  className?: string
}

/**
 * Read-only JavaScript source. Shiki highlights it in the browser without
 * evaluating it; a large plugin source skips highlighting so the sheet stays
 * responsive.
 */
export function JavaScriptViewer(props: JavaScriptViewerProps) {
  if (props.value.length > HIGHLIGHT_LIMIT) {
    return (
      <pre
        className={cn(
          'overflow-auto p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap',
          props.className
        )}
      >
        {props.value}
      </pre>
    )
  }
  return (
    <div className={cn('overflow-auto', props.className)}>
      <CodeBlock
        code={props.value}
        language='javascript'
        showLineNumbers
        className='rounded-none border-0'
      />
    </div>
  )
}
