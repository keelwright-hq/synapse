using System.Threading.Tasks;
using Acme.People.Client;

namespace Edge;

public sealed class PeopleRepository
{
    private readonly IPeopleClient _people;

    public PeopleRepository(IPeopleClient people)
    {
        _people = people;
    }

    public Task<Person> FindAsync(string id) => _people.GetAsync(id);
}
