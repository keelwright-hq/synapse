namespace Billing;

// billing's own interface with the package's name: not the people service.
public interface IPeopleClient
{
    string Name(string id);
}

public sealed class Payer
{
    private readonly IPeopleClient _people;

    public Payer(IPeopleClient people)
    {
        _people = people;
    }
}
