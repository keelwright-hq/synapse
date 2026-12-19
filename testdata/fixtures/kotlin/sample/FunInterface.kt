package demo

// A `fun interface` (SAM interface) and its uses. Grammar 0.3.2 did not
// parse the `fun` modifier, so Pricer and its method were lost (SYN-167).
fun interface Pricer {
    fun price(amount: Long): Long
}

class FlatPricer : Pricer {
    override fun price(amount: Long): Long = amount
}

fun charge(pricer: Pricer, amount: Long): Long = pricer.price(amount)

fun halfPrice(): Pricer = Pricer { it / 2 }
