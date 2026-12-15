import { useMe } from '../lib/api.ts'
import { Layout } from '../ui/Layout.tsx'
import { Loading } from '../ui/ui.tsx'
import { SignIn } from './SignIn.tsx'

/** Everything behind sign-in: shows the sign-in page until someone is signed in. */
export function SignedIn() {
  const me = useMe()
  if (me.isPending) {
    return (
      <div className="p-8">
        <Loading />
      </div>
    )
  }
  if (!me.data) return <SignIn />
  return <Layout />
}

