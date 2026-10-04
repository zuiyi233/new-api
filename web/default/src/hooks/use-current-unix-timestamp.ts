import { useEffect, useState } from 'react'

export function useCurrentUnixTimestamp(): number | null {
  const [timestamp, setTimestamp] = useState<number | null>(null)

  useEffect(() => {
    setTimestamp(Math.floor(Date.now() / 1000))
  }, [])

  return timestamp
}
